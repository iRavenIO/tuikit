package account

import (
	"os"
	"strings"
	"testing"
)

func TestAccounts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if l, _, err := Load(); err != nil || len(l) != 0 {
		t.Fatalf("no file is no accounts: %v %v", l, err)
	}
	ic := Account{Kind: ICloud, User: "Me@iCloud.com"}
	g1 := Account{Kind: Google, User: "me@gmail.com"}
	g2 := Account{Kind: Google, User: "me@work.com"}
	for _, a := range []Account{ic, g1, g2, g1} {
		if err := Add(a); err != nil {
			t.Fatal(err)
		}
	}
	SetPasswordCommand("pass show icloud")
	l, o, err := Load()
	if err != nil || len(l) != 3 || o.PasswordCommand != "pass show icloud" {
		t.Fatalf("%v %+v %v", l, o, err)
	}
	if l.Label(ic.ID()) != "iCloud" || l.Label(g1.ID()) != "Google (me@gmail.com)" {
		t.Fatalf("labels: %q %q", l.Label(ic.ID()), l.Label(g1.ID()))
	}
	if a, err := l.Find("icloud"); err != nil || a.ID() != "icloud:me@icloud.com" {
		t.Fatalf("find icloud: %v %v", a, err)
	}
	if _, err := l.Find("google"); err == nil || !strings.Contains(err.Error(), "2 accounts") {
		t.Fatalf("two Google accounts must be named: %v", err)
	}
	if a, err := l.Find("me@work.com"); err != nil || a != g2 {
		t.Fatalf("find by address: %v %v", a, err)
	}
	Remove(g1)
	l, _, _ = Load()
	if len(l) != 2 || l.Label(g2.ID()) != "Google" {
		t.Fatalf("after remove: %v", l)
	}
	if fi, _ := os.Stat(Path()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file must be private: %v", fi.Mode())
	}
}
