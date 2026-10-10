package davcache

import (
	"context"
	"errors"
	"net"
	"net/url"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/dav"
)

// Sync: first the outbox goes out, then each collection whose ctag changed
// asks what changed since its sync token and fetches only that. A refused
// token means a full resync of that collection. Objects with a change still
// waiting in the outbox are not overwritten. Each account syncs on its own:
// one that is offline or refuses its login keeps its collections as they
// were, and the others go on.

// Report says what a sync did.
type Report struct {
	Sent      int              // changes from the outbox
	Fetched   int              // objects read from the server
	Removed   int              // objects gone from the server
	Conflicts []string         // titles of changes refused because the object changed elsewhere
	Offline   bool             // no account could be reached; the outbox waits
	Failed    map[string]error // accounts (by ID) that could not sync, and why
}

// Lister lists an account's collections as the server has them now (Href,
// Name, Color, CTag, ReadOnly). It may keep what it found (an iCloud home)
// in the cache's Homes.
type Lister func(ctx context.Context, a account.Account, c *dav.Client, cache *Cache) ([]Collection, error)

// Connector gives the client of one account.
type Connector func(account.Account) (*dav.Client, error)

// Sync brings the cache up to date with every account.
func (c *Cache) Sync(ctx context.Context, kind dav.Kind, accounts []account.Account, connect Connector, list Lister) (Report, error) {
	rep := Report{Failed: map[string]error{}}
	clients := map[string]*dav.Client{}
	clientOf := func(a account.Account) (*dav.Client, error) {
		if cl, ok := clients[a.ID()]; ok {
			return cl, nil
		}
		cl, err := connect(a)
		if err != nil {
			return nil, err
		}
		clients[a.ID()] = cl
		return cl, nil
	}
	c.ClaimLegacy(accounts)
	if err := c.flush(ctx, kind, &rep, func(col *Collection) (*dav.Client, error) {
		for _, a := range accounts {
			if a.ID() == col.Account {
				return clientOf(a)
			}
		}
		return nil, errors.New("its account is gone")
	}); err != nil {
		return rep, err
	}

	offline := 0
	var cols []*Collection
	for _, a := range accounts {
		synced, err := c.syncAccount(ctx, kind, a, clientOf, list, &rep)
		if err != nil {
			if IsOffline(err) {
				offline++
			} else {
				rep.Failed[a.ID()] = err
			}
			for _, col := range c.Collections { // keep what is cached for it
				if col.Account == a.ID() {
					cols = append(cols, col)
				}
			}
			continue
		}
		cols = append(cols, synced...)
	}
	c.Collections = cols // collections of accounts that are gone go with them
	if offline > 0 && offline == len(accounts) {
		rep.Offline = true
		return rep, nil
	}
	if len(rep.Failed) < len(accounts) {
		c.Synced = Now()
	}
	return rep, nil
}

func (c *Cache) syncAccount(ctx context.Context, kind dav.Kind, a account.Account, clientOf func(account.Account) (*dav.Client, error), list Lister, rep *Report) ([]*Collection, error) {
	cl, err := clientOf(a)
	if err != nil {
		return nil, err
	}
	found, err := list(ctx, a, cl, c)
	if err != nil {
		return nil, err
	}
	keep := make([]*Collection, 0, len(found))
	for _, f := range found {
		st := c.Collection(f.Href)
		if st == nil || st.Href != f.Href {
			st = &Collection{Href: f.Href, Objects: map[string]dav.Object{}}
		}
		st.Account, st.Name, st.Color, st.ReadOnly = a.ID(), f.Name, f.Color, f.ReadOnly
		keep = append(keep, st)
		if st.CTag == f.CTag && st.SyncToken != "" && f.CTag != "" {
			continue
		}
		if err := c.syncCollection(ctx, kind, cl, st, rep); err != nil {
			return nil, err
		}
		st.CTag = f.CTag
	}
	return keep, nil
}

func (c *Cache) syncCollection(ctx context.Context, kind dav.Kind, cl *dav.Client, st *Collection, rep *Report) error {
	full := st.SyncToken == ""
	res, err := cl.Sync(ctx, st.Href, st.SyncToken)
	if errors.Is(err, dav.ErrSyncToken) {
		full = true
		res, err = cl.Sync(ctx, st.Href, "")
	}
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var fetch []string
	for _, o := range res.Changed {
		seen[o.Href] = true
		if c.Pending(o.Href) {
			continue
		}
		if cur, ok := st.Objects[o.Href]; !ok || cur.ETag != o.ETag || o.ETag == "" {
			fetch = append(fetch, o.Href)
		}
	}
	for _, href := range res.Deleted {
		if _, ok := st.Objects[href]; ok && !c.Pending(href) {
			delete(st.Objects, href)
			rep.Removed++
		}
	}
	if full {
		for href := range st.Objects {
			if !seen[href] && !c.Pending(href) {
				delete(st.Objects, href)
				rep.Removed++
			}
		}
	}
	if len(fetch) > 0 {
		objs, err := cl.MultiGet(ctx, st.Href, fetch, kind)
		if err != nil {
			return err
		}
		for _, o := range objs {
			st.Objects[o.Href] = o
			rep.Fetched++
		}
	}
	st.SyncToken = res.Token
	return nil
}

// flush sends the outbox in order. A change refused because the object
// changed elsewhere is dropped (the server's version comes in with the
// sync); a change whose account cannot be reached or signed in waits.
func (c *Cache) flush(ctx context.Context, kind dav.Kind, rep *Report, clientFor func(*Collection) (*dav.Client, error)) error {
	for i := 0; i < len(c.Outbox); {
		ch := c.Outbox[i]
		col := c.Collection(ch.Collection)
		if col == nil {
			c.Outbox = append(c.Outbox[:i], c.Outbox[i+1:]...) // its account was removed
			continue
		}
		cl, err := clientFor(col)
		if err != nil {
			i++
			continue
		}
		var etag string
		switch ch.Op {
		case "put":
			etag, err = cl.Put(ctx, ch.Href, ch.Data, ch.ETag, kind)
		case "delete":
			err = cl.Delete(ctx, ch.Href, ch.ETag)
		}
		switch {
		case errors.Is(err, dav.ErrConflict):
			rep.Conflicts = append(rep.Conflicts, ch.Title)
			delete(col.Objects, ch.Href)
			col.CTag = "" // read it again
		case err != nil && (IsOffline(err) || errors.Is(err, dav.ErrAuth)):
			i++ // waits for the next sync
			continue
		case err != nil:
			return err
		default:
			rep.Sent++
			if ch.Op == "put" {
				col.Objects[ch.Href] = dav.Object{Href: ch.Href, ETag: etag, Data: ch.Data}
			}
			col.CTag = "" // pick up the server's etag and anything else
		}
		c.Outbox = append(c.Outbox[:i], c.Outbox[i+1:]...)
		// Saved after each one, so a crash never sends a change twice.
		if err := c.Save(); err != nil {
			return err
		}
	}
	return nil
}

// IsOffline is a network failure, as opposed to the server saying no.
func IsOffline(err error) bool {
	var ne net.Error
	var ue *url.Error
	return errors.As(err, &ne) || errors.As(err, &ue)
}
