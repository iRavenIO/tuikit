package davtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitlab.com/koushamad/tuikit/dav"
)

// The fake and the dav client together, both kinds.
func TestFakeWithClient(t *testing.T) {
	s := New(t, "u", "p")
	s.AddCollection("card", "Contacts", "", true)
	s.AddCollection("cal", "Home", "#FF0000FF", false)
	ctx := context.Background()
	c := dav.NewClient(s.URL+"/", "u", "p")
	if _, err := dav.NewClient(s.URL+"/", "u", "x").Discover(ctx, dav.Addressbooks); !errors.Is(err, dav.ErrAuth) {
		t.Fatalf("a wrong password: %v", err)
	}
	home, err := c.Discover(ctx, dav.Addressbooks)
	if err != nil || home != s.URL+"/home/" {
		t.Fatalf("home %q %v", home, err)
	}
	card := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\nUID:a\r\nEND:VCARD\r\n"
	etag, err := c.Put(ctx, s.Href("card")+"a.vcf", card, "", dav.Addressbooks)
	if err != nil || etag == "" {
		t.Fatal(err)
	}
	res, err := c.Sync(ctx, s.Href("card"), "")
	if err != nil || len(res.Changed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	objs, err := c.MultiGet(ctx, s.Href("card"), []string{res.Changed[0].Href}, dav.Addressbooks)
	if err != nil || len(objs) != 1 || !strings.Contains(objs[0].Data, "FN:A") {
		t.Fatalf("%+v %v", objs, err)
	}
	if err := c.Delete(ctx, objs[0].Href, objs[0].ETag); err != nil {
		t.Fatal(err)
	}
	res2, _ := c.Sync(ctx, s.Href("card"), res.Token)
	if len(res2.Deleted) != 1 {
		t.Fatalf("deleted: %+v", res2)
	}
}

// A server that wants a token (Google) is first synced by listing.
func TestFirstSyncByListing(t *testing.T) {
	s := New(t, "u", "p")
	s.NeedToken = true
	s.AddCollection("card", "Contacts", "", true)
	s.Put("card", "a.vcf", "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\nUID:a\r\nEND:VCARD\r\n")
	c := dav.NewClient(s.URL+"/", "u", "p")
	res, err := c.Sync(context.Background(), s.Href("card"), "")
	if err != nil || len(res.Changed) != 1 || res.Token == "" {
		t.Fatalf("%+v %v", res, err)
	}
	s.Put("card", "b.vcf", "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:B\r\nUID:b\r\nEND:VCARD\r\n")
	res2, err := c.Sync(context.Background(), s.Href("card"), res.Token)
	if err != nil || len(res2.Changed) != 1 || !strings.HasSuffix(res2.Changed[0].Href, "b.vcf") {
		t.Fatalf("then by token: %+v %v", res2, err)
	}
}
