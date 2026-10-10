package davcache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/dav"
)

func TestSavesWhereItWasRead(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Collections = []*Collection{{Href: "/a/", Name: "A", Objects: map[string]dav.Object{}}}
	c.Save()
	c.Close()
	// Read it back (now from a file), change it, save: same file, no other.
	c, _ = Open(dir)
	c.Queue(Change{Op: "put", Collection: "/a/", Href: "/a/1", Data: "x"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := os.Stat("cache.json"); err == nil {
		os.Remove("cache.json")
		t.Fatal("saved into the working directory")
	}
	c, _ = Open(dir)
	defer c.Close()
	if len(c.Outbox) != 1 || len(c.Collection("A").Objects) != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestReadsCaltuisOldCache(t *testing.T) {
	dir := t.TempDir()
	old := `{"calendars":[{"href":"/cal/home/","name":"Home","objects":{}}],"home":"/cal/",` +
		`"outbox":[{"op":"put","calendar":"/cal/home/","href":"/cal/home/1.ics","data":"x","title":"T"}]}`
	os.WriteFile(filepath.Join(dir, "cache.json"), []byte(old), 0o600)
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if len(c.Collections) != 1 || c.Outbox[0].Collection != "/cal/home/" {
		t.Fatalf("%+v", c)
	}
	c.ClaimLegacy([]account.Account{{Kind: account.Google, User: "g@x"}, {Kind: account.ICloud, User: "i@x"}})
	if c.Collections[0].Account != "icloud:i@x" || c.Homes["icloud:i@x"] != "/cal/" {
		t.Fatalf("claimed: %+v %v", c.Collections[0], c.Homes)
	}
	c.Save()
	raw, _ := os.ReadFile(filepath.Join(dir, "cache.json"))
	if strings.Contains(string(raw), `"calendars"`) || !strings.Contains(string(raw), `"collections"`) {
		t.Fatalf("written in the new form: %s", raw)
	}
}

func TestQueueMergesAndCancels(t *testing.T) {
	c := &Cache{Collections: []*Collection{{Href: "/a/", Name: "A", Objects: map[string]dav.Object{}}}}
	c.Queue(Change{Op: "put", Collection: "/a/", Href: "/a/1", Data: "one"})
	c.Queue(Change{Op: "put", Collection: "/a/", Href: "/a/1", Data: "two"})
	if len(c.Outbox) != 1 || c.Outbox[0].Data != "two" || c.Outbox[0].ETag != "" {
		t.Fatalf("two edits are one create: %+v", c.Outbox)
	}
	c.Queue(Change{Op: "delete", Collection: "/a/", Href: "/a/1"})
	if len(c.Outbox) != 0 || len(c.Collections[0].Objects) != 0 {
		t.Fatalf("made and deleted before it went out: %+v", c.Outbox)
	}
}
