// Package auth signs the tools in, once for all of them: iCloud with an
// app-specific password, Google in the browser. Passwords and Google's
// sign-ins go into the system keychain under "tui" (macOS Keychain, the
// Secret Service on Linux), or, where there is none, into a file only the
// user can read. Nothing here ever prints a password or a token.
package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/dav"
	"gitlab.com/koushamad/tuikit/fsx"
)

// Service is the keychain service every tool's sign-ins are kept under.
const Service = "tui"

// ICloudCalDAV is where an iCloud login is checked; tests point it at a
// fake iCloud.
var ICloudCalDAV = "https://caldav.icloud.com/"

// AppleSecurityPage is where app-specific passwords are made.
const AppleSecurityPage = "https://account.apple.com/account/manage/section/security"

// ErrNotSignedIn means there is no account, or no sign-in for one.
var ErrNotSignedIn = errors.New("not signed in")

// IO is what a sign-in talks through, so tests can drive it.
type IO struct {
	Tool      string // the tool signing in ("caltui"), for what is said
	In        *bufio.Reader
	Out       io.Writer
	Secret    func(watch func() (string, bool)) (string, error) // reads the password, watching the clipboard
	Clipboard func() (string, bool)                             // nil: no clipboard to watch
	Open      func(url string) bool                             // opens a page in the browser
	Keychain  bool                                              // false: there is no keychain (tests)
}

func passwordFile() string { return filepath.Join(account.Dir(), "password") }

// Password finds an iCloud account's app-specific password and says where
// it came from. password_command, TUI_PASSWORD and the password file
// belong to the first iCloud account; every account has its keychain
// entry.
func Password(user string) (pw, source string, err error) {
	list, opts, err := account.Load()
	if err != nil {
		return "", "", err
	}
	first, ok := list.FirstICloud()
	isFirst := !ok || strings.EqualFold(first.User, user)
	if pw, err := keyring.Get(Service, strings.ToLower(user)); err == nil && pw != "" {
		return pw, "keychain", nil
	}
	if !isFirst {
		return "", "", fmt.Errorf("%w: no password for %s", ErrNotSignedIn, user)
	}
	if opts.PasswordCommand != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", opts.PasswordCommand)
		cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr // it may ask, e.g. for a GPG passphrase
		out, err := cmd.Output()
		if err != nil {
			return "", "", fmt.Errorf("password_command failed: %v", err)
		}
		if pw := strings.TrimRight(string(out), "\r\n"); pw != "" {
			return pw, "password_command", nil
		}
		return "", "", errors.New("password_command printed nothing")
	}
	if pw := os.Getenv("TUI_PASSWORD"); pw != "" {
		return pw, "TUI_PASSWORD", nil
	}
	fi, err := os.Stat(passwordFile())
	if errors.Is(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("%w: no password for %s", ErrNotSignedIn, user)
	}
	if err != nil {
		return "", "", err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", "", fmt.Errorf("%s can be read by others; make it private with: chmod 600 %s", passwordFile(), passwordFile())
	}
	data, err := os.ReadFile(passwordFile())
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(data)), "file", nil
}

// LoginICloud walks the user through signing in: the Apple ID, then
// Apple's page in the browser to make an app-specific password, which is
// taken from the clipboard as soon as it is copied (or typed or pasted).
// It is checked with iCloud, kept, and the account added.
func LoginICloud(ctx context.Context, lio IO) (account.Account, error) {
	tool := lio.Tool
	list, _, _ := account.Load()
	suggested := ""
	if a, ok := list.FirstICloud(); ok {
		suggested = a.User
	}
	fmt.Fprintln(lio.Out, "Sign in to iCloud")
	fmt.Fprintln(lio.Out)
	prompt := "1. Your Apple ID (the email you sign in to iCloud with): "
	if suggested != "" {
		prompt = "1. Your Apple ID [" + suggested + "]: "
	}
	fmt.Fprint(lio.Out, prompt)
	line, err := lio.In.ReadString('\n')
	if err != nil && line == "" {
		return account.Account{}, errors.New("no Apple ID given")
	}
	user := strings.TrimSpace(line)
	if user == "" {
		user = suggested
	}
	if user == "" {
		return account.Account{}, errors.New("no Apple ID given")
	}

	fmt.Fprintln(lio.Out)
	fmt.Fprintf(lio.Out, "2. %s needs an app-specific password from Apple (your normal password\n", tool)
	fmt.Fprintln(lio.Out, "   does not work for these apps). One password serves all the tools.")
	if lio.Open != nil && lio.Open(AppleSecurityPage) {
		fmt.Fprintln(lio.Out, "   Apple's account page is opening in your browser. There:")
	} else {
		fmt.Fprintln(lio.Out, "   Open "+AppleSecurityPage+" and there:")
	}
	fmt.Fprintln(lio.Out, "     - sign in with your Apple ID")
	fmt.Fprintln(lio.Out, "     - choose App-Specific Passwords, then +")
	fmt.Fprintln(lio.Out, "     - give it a name (tui) and copy the password Apple shows")
	fmt.Fprintln(lio.Out)

	var rejected []string // passwords iCloud refused, not to be taken again
	watch := func() (string, bool) { return "", false }
	if lio.Clipboard != nil {
		fmt.Fprintf(lio.Out, "3. Copy it and %s takes it from the clipboard, or paste or type it here.\n", tool)
		var last time.Time
		watch = func() (string, bool) {
			if time.Since(last) < 600*time.Millisecond {
				return "", false
			}
			last = time.Now()
			text, ok := lio.Clipboard()
			pw := strings.TrimSpace(text)
			if !ok || !AppPasswordRe.MatchString(pw) || slices.Contains(rejected, pw) {
				return "", false
			}
			return pw, true
		}
	} else {
		fmt.Fprintln(lio.Out, "3. Paste or type it here.")
	}

	for attempt := 1; ; attempt++ {
		fmt.Fprint(lio.Out, "   App-specific password: ")
		pw, err := lio.Secret(watch)
		if err != nil {
			return account.Account{}, err
		}
		pw = CleanPassword(pw)
		if pw == "" {
			return account.Account{}, errors.New("no password given")
		}
		if !AppPasswordRe.MatchString(pw) {
			fmt.Fprintf(lio.Out, "   That does not look like an app-specific password (%s);\n", PasswordShape(pw))
			fmt.Fprintln(lio.Out, "   they look like abcd-efgh-ijkl-mnop. If it is your normal Apple password, iCloud")
			fmt.Fprintln(lio.Out, "   refuses it, and too many refused tries can lock your Apple ID for a while.")
			fmt.Fprint(lio.Out, "   Send it anyway? [y/N] ")
			ans, _ := lio.In.ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
				if attempt >= 3 {
					return account.Account{}, errors.New("not signed in")
				}
				continue
			}
		}

		fmt.Fprintln(lio.Out, "   Checking with iCloud...")
		c := dav.NewClient(ICloudCalDAV, user, pw)
		_, err = c.Discover(ctx, dav.Calendars)
		if errors.Is(err, dav.ErrAuth) {
			rejected = append(rejected, pw)
			if attempt >= 3 {
				return account.Account{}, fmt.Errorf("iCloud refused the login.\nThe Apple ID must be the email you sign in to iCloud with, and the password a\nnew app-specific one (each is shown only once). TUI_DEBUG=1 %s login icloud\nshows iCloud's answer", tool)
			}
			fmt.Fprintln(lio.Out, "   iCloud refused it. Check the Apple ID above, make a new app-specific password")
			fmt.Fprintln(lio.Out, "   and copy it (Apple shows each one only once).")
			continue
		}
		if err != nil {
			return account.Account{}, fmt.Errorf("iCloud cannot be reached; check the network and try again (%v)", err)
		}
		a := account.Account{Kind: account.ICloud, User: user}
		where, err := keepSecret(lio, strings.ToLower(user), pw, passwordFile(), "password")
		if err != nil {
			return account.Account{}, err
		}
		if err := account.Add(a); err != nil {
			return account.Account{}, err
		}
		fmt.Fprintf(lio.Out, "\nSigned in to iCloud as %s; the password is in %s.\n", user, where)
		return a, nil
	}
}

// keepSecret stores a password or a token: the keychain, else (asked) a
// file only the user can read.
func keepSecret(lio IO, key, secret, file, what string) (string, error) {
	if lio.Keychain {
		if err := keyring.Set(Service, key, secret); err == nil {
			return "the system keychain", nil
		}
	}
	fmt.Fprintf(lio.Out, "There is no keychain here. Keep the %s in %s, readable only by you? [y/N] ", what, file)
	ans, _ := lio.In.ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
		return "", fmt.Errorf("the %s was not kept", what)
	}
	if err := fsx.WriteFileAtomic(file, []byte(secret+"\n"), 0o600); err != nil {
		return "", err
	}
	return file, nil
}

// Forget signs out of an account: its keychain entry and files go, and it
// leaves the list. What a tool cached for it is the tool's to remove.
func Forget(a account.Account) error {
	switch a.Kind {
	case account.ICloud:
		_ = keyring.Delete(Service, strings.ToLower(a.User))
		list, _, _ := account.Load()
		if first, ok := list.FirstICloud(); ok && strings.EqualFold(first.User, a.User) {
			os.Remove(passwordFile())
		}
	case account.Google:
		_ = keyring.Delete(Service, googleKey(a.User))
		os.Remove(googleTokenFile(a.User))
	}
	return account.Remove(a)
}
