// Package account is the list of accounts all the tools share: sign in
// once, in any of them, and the others have the account too. The list is
// ~/.config/tui/accounts, one "kind = address" a line:
//
//	icloud = me@icloud.com
//	google = me@gmail.com
//	password_command = pass show icloud   # the first iCloud account's password
package account

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/tuikit/fsx"
)

const (
	ICloud = "icloud"
	Google = "google"
)

type Account struct {
	Kind string // ICloud or Google
	User string // the Apple ID or the Google address
}

// ID is how a cache names the account: "icloud:me@example.com".
func (a Account) ID() string { return a.Kind + ":" + strings.ToLower(a.User) }

// KindName is how a kind of account is called.
func KindName(kind string) string {
	if kind == Google {
		return "Google"
	}
	return "iCloud"
}

// List is the accounts, in the order they were added.
type List []Account

// Options are the settings of the accounts file.
type Options struct {
	PasswordCommand string // prints the first iCloud account's password
}

func Dir() string  { return fsx.ConfigDir("tui") }
func Path() string { return filepath.Join(Dir(), "accounts") }

// Load reads the accounts; no file is no accounts.
func Load() (List, Options, error) {
	var l List
	var o Options
	f, err := os.Open(Path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, o, nil
	}
	if err != nil {
		return nil, o, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		key, val, ok := line(sc.Text())
		if !ok {
			continue
		}
		switch key {
		case ICloud, Google:
			l = l.with(Account{Kind: key, User: val})
		case "password_command":
			o.PasswordCommand = val
		default:
			return l, o, fmt.Errorf("%s line %d: unknown %q", Path(), n, key)
		}
	}
	return l, o, sc.Err()
}

func line(s string) (key, val string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", "", false
	}
	key, val, ok = strings.Cut(s, "=")
	return strings.TrimSpace(key), strings.TrimSpace(val), ok && strings.TrimSpace(val) != ""
}

func (l List) with(a Account) List {
	for _, b := range l {
		if b.ID() == a.ID() {
			return l
		}
	}
	return append(l, a)
}

// Get is the account with that ID.
func (l List) Get(id string) (Account, bool) {
	for _, a := range l {
		if a.ID() == id {
			return a, true
		}
	}
	return Account{}, false
}

// FirstICloud is the first iCloud account (the one password_command and
// the password file belong to).
func (l List) FirstICloud() (Account, bool) {
	for _, a := range l {
		if a.Kind == ICloud {
			return a, true
		}
	}
	return Account{}, false
}

// Label is an account as a window names it: "iCloud", or "iCloud
// (me@example.com)" when there are two of a kind.
func (l List) Label(id string) string {
	a, ok := l.Get(id)
	if !ok {
		return id
	}
	n := 0
	for _, b := range l {
		if b.Kind == a.Kind {
			n++
		}
	}
	if n > 1 {
		return KindName(a.Kind) + " (" + a.User + ")"
	}
	return KindName(a.Kind)
}

// Find finds an account by kind ("google"), address, or both
// ("google:me@gmail.com").
func (l List) Find(ref string) (Account, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	var hits []Account
	for _, a := range l {
		if ref == a.ID() || ref == strings.ToLower(a.User) || ref == a.Kind || ref == strings.ToLower(KindName(a.Kind)) {
			hits = append(hits, a)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return Account{}, fmt.Errorf("no account %q", ref)
	}
	return Account{}, fmt.Errorf("%q could be %d accounts; name it with its address", ref, len(hits))
}

// Add puts an account in the list (once).
func Add(a Account) error {
	return edit(func(lines []string) []string {
		for _, s := range lines {
			if k, v, ok := line(s); ok && k == a.Kind && strings.EqualFold(v, a.User) {
				return lines
			}
		}
		return append(lines, a.Kind+" = "+a.User)
	})
}

// Remove takes an account out of the list.
func Remove(a Account) error {
	return edit(func(lines []string) []string {
		var out []string
		for _, s := range lines {
			if k, v, ok := line(s); ok && k == a.Kind && strings.EqualFold(v, a.User) {
				continue
			}
			out = append(out, s)
		}
		return out
	})
}

// SetPasswordCommand sets (or, with "", removes) password_command.
func SetPasswordCommand(cmd string) error {
	return edit(func(lines []string) []string {
		var out []string
		for _, s := range lines {
			if k, _, ok := line(s); ok && k == "password_command" {
				continue
			}
			out = append(out, s)
		}
		if cmd != "" {
			out = append(out, "password_command = "+cmd)
		}
		return out
	})
}

// edit changes the file under a lock, so two tools signing in at once do
// not lose each other's account.
func edit(change func([]string) []string) error {
	unlock, err := fsx.Lock(filepath.Join(Dir(), "accounts.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	data, err := os.ReadFile(Path())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var lines []string
	if t := strings.TrimRight(string(data), "\n"); t != "" {
		lines = strings.Split(t, "\n")
	}
	lines = change(lines)
	return fsx.WriteFileAtomic(Path(), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}
