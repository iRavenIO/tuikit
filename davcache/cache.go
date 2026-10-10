// Package davcache is the local cache of a CalDAV or CardDAV tool: every
// collection (a calendar, an address book) with its objects as the server
// has them (data, etag, sync state), so a window opens at once and works
// offline, and an outbox of changes that go out with the next sync. One
// JSON file, written atomically, under a lock shared by the window and the
// commands.
package davcache

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/dav"
	"gitlab.com/koushamad/tuikit/fsx"
)

// Collection is one calendar or address book in the cache.
type Collection struct {
	Href      string                `json:"href"`
	Name      string                `json:"name"`
	Color     string                `json:"color"` // #RRGGBB
	CTag      string                `json:"ctag"`
	SyncToken string                `json:"sync_token"`
	ReadOnly  bool                  `json:"read_only,omitempty"` // shown, not writable
	Account   string                `json:"account,omitempty"`   // the account's ID
	Hidden    bool                  `json:"hidden,omitempty"`
	Objects   map[string]dav.Object `json:"objects"` // by href
}

// Change is a write waiting in the outbox.
type Change struct {
	Op         string `json:"op"` // "put" or "delete"
	Collection string `json:"collection"`
	Href       string `json:"href"`
	ETag       string `json:"etag"` // the server version it was made on; "" for a new object
	Data       string `json:"data,omitempty"`
	Title      string `json:"title"`
}

// Cache is the whole cache.
type Cache struct {
	Collections []*Collection     `json:"collections"`
	Outbox      []Change          `json:"outbox,omitempty"`
	Homes       map[string]string `json:"homes,omitempty"` // an account's collection home, by account ID
	Synced      time.Time         `json:"synced"`

	dir        string
	unlock     func()
	legacyHome string // caltui's one iCloud home, from before accounts
}

// Now is the clock (tests replace it).
var Now = time.Now

func (c *Cache) path() string { return filepath.Join(c.dir, "cache.json") }

// Path is where the cache of dir is kept.
func Path(dir string) string { return filepath.Join(dir, "cache.json") }

// Open reads the cache in dir and holds its lock until Close. An empty or
// missing cache is an empty one.
func Open(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := fsx.Lock(filepath.Join(dir, "cache.lock"))
	if err != nil {
		return nil, err
	}
	c, _, err := read(dir)
	if err != nil {
		unlock()
		return nil, err
	}
	c.unlock = unlock
	return c, nil
}

// Snapshot reads the cache without its lock (it is replaced atomically, so
// a read never sees half of it), for a window to show while a sync holds
// the lock; also when it was written.
func Snapshot(dir string) (*Cache, time.Time, error) { return read(dir) }

func read(dir string) (*Cache, time.Time, error) {
	c := &Cache{dir: dir}
	fi, err := os.Stat(c.path())
	if errors.Is(err, os.ErrNotExist) {
		return c, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := os.ReadFile(c.path())
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := c.unmarshal(data); err != nil {
		return nil, time.Time{}, errors.New("the cache is damaged; remove " + c.path() + " and sync again")
	}
	for _, col := range c.Collections {
		if col.Objects == nil {
			col.Objects = map[string]dav.Object{}
		}
	}
	return c, fi.ModTime(), nil
}

// unmarshal also reads caltui's cache from before davcache, which said
// "calendars", "calendar" and kept one iCloud "home".
func (c *Cache) unmarshal(data []byte) error {
	type plain Cache
	var old struct {
		plain
		Calendars []*Collection `json:"calendars"`
		Home      string        `json:"home"`
		Outbox    []struct {
			Change
			Calendar string `json:"calendar"`
		} `json:"outbox"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}
	dir := c.dir
	*c = Cache(old.plain)
	c.dir = dir
	if c.Collections == nil {
		c.Collections = old.Calendars
	}
	c.Outbox = nil
	for _, ch := range old.Outbox {
		if ch.Collection == "" {
			ch.Collection = ch.Calendar
		}
		c.Outbox = append(c.Outbox, ch.Change)
	}
	if old.Home != "" {
		c.legacyHome = old.Home
	}
	return nil
}

// Save writes the cache; Close releases the lock.
func (c *Cache) Save() error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(c.path(), data, 0o600)
}

func (c *Cache) Close() {
	if c.unlock != nil {
		c.unlock()
		c.unlock = nil
	}
}

// Collection finds a collection by href or by name (any case).
func (c *Cache) Collection(ref string) *Collection {
	for _, col := range c.Collections {
		if col.Href == ref {
			return col
		}
	}
	for _, col := range c.Collections {
		if strings.EqualFold(col.Name, ref) {
			return col
		}
	}
	return nil
}

// Queue records a change: it shows in the cache at once and waits in the
// outbox until it is sent. Several changes to one object become one.
func (c *Cache) Queue(ch Change) {
	createdHere := false
	for i, old := range c.Outbox {
		if old.Href == ch.Href {
			ch.ETag = old.ETag // still made on the version the server has
			createdHere = old.Op == "put" && old.ETag == ""
			c.Outbox = append(c.Outbox[:i], c.Outbox[i+1:]...)
			break
		}
	}
	col := c.Collection(ch.Collection)
	if ch.Op == "put" {
		if col != nil {
			col.Objects[ch.Href] = dav.Object{Href: ch.Href, ETag: ch.ETag, Data: ch.Data}
		}
	} else {
		if col != nil {
			delete(col.Objects, ch.Href)
		}
		if createdHere {
			return // made and deleted before it ever went out
		}
	}
	c.Outbox = append(c.Outbox, ch)
}

// Pending is whether a change to href waits in the outbox.
func (c *Cache) Pending(href string) bool {
	for _, ch := range c.Outbox {
		if ch.Href == href {
			return true
		}
	}
	return false
}

// DropAccount forgets an account's collections and its changes.
func (c *Cache) DropAccount(id string) {
	var keep []*Collection
	gone := map[string]bool{}
	for _, col := range c.Collections {
		if col.Account == id {
			gone[col.Href] = true
			continue
		}
		keep = append(keep, col)
	}
	c.Collections = keep
	var out []Change
	for _, ch := range c.Outbox {
		if !gone[ch.Collection] {
			out = append(out, ch)
		}
	}
	c.Outbox = out
	delete(c.Homes, id)
}

// ClaimLegacy gives collections cached before there were accounts (with
// none) to the first iCloud account, and the old home with them.
func (c *Cache) ClaimLegacy(accounts []account.Account) {
	for _, a := range accounts {
		if a.Kind != account.ICloud {
			continue
		}
		for _, col := range c.Collections {
			if col.Account == "" {
				col.Account = a.ID()
			}
		}
		if c.legacyHome != "" {
			if c.Homes == nil {
				c.Homes = map[string]string{}
			}
			if c.Homes[a.ID()] == "" {
				c.Homes[a.ID()] = c.legacyHome
			}
			c.legacyHome = ""
		}
		return
	}
}
