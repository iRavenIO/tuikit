package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
	"gitlab.com/koushamad/tuikit/account"
	"golang.org/x/oauth2"
)

// Google: one OAuth client ("tui", a Desktop app in its Google Cloud
// project) for all the tools, set at build time:
//
//	-ldflags "-X gitlab.com/koushamad/tuikit/auth.GoogleClientID=... -X ...GoogleClientSecret=..."
//
// An installed app cannot keep a secret, and Google does not count this one
// as one; it stays out of the repositories all the same. TUI_GOOGLE_CLIENT_ID
// and _SECRET override them (development, tests).
var (
	GoogleClientID     = ""
	GoogleClientSecret = ""
)

var (
	GoogleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleTokenURL = "https://oauth2.googleapis.com/token"
)

// The permissions the tools ask Google for; each tool asks for its own the
// first time it is used, and Google adds them to the same sign-in.
const (
	ScopeCalendar = "https://www.googleapis.com/auth/calendar"
	ScopeContacts = "https://www.googleapis.com/auth/carddav"
	ScopeMail     = "https://mail.google.com/"
)

var identityScopes = []string{"openid", "email"}

// ScopeName is a permission as Google's page names it.
func ScopeName(scope string) string {
	switch scope {
	case ScopeCalendar:
		return "See, edit, share and permanently delete all the calendars"
	case ScopeContacts:
		return "See, edit, download and permanently delete your contacts"
	case ScopeMail:
		return "Read, compose, send and permanently delete all your email from Gmail"
	}
	return scope
}

// NeedScopeError: the Google sign-in lacks a permission the tool needs.
type NeedScopeError struct {
	User    string
	Missing []string
}

func (e *NeedScopeError) Error() string {
	var names []string
	for _, s := range e.Missing {
		names = append(names, "\""+ScopeName(s)+"\"")
	}
	return fmt.Sprintf("Google has not given access to this for %s yet: sign in to Google again and tick %s",
		e.User, strings.Join(names, " and "))
}

func oauthConfig(redirect string, scopes []string) (*oauth2.Config, error) {
	id, secret := GoogleClientID, GoogleClientSecret
	if v := os.Getenv("TUI_GOOGLE_CLIENT_ID"); v != "" {
		id, secret = v, os.Getenv("TUI_GOOGLE_CLIENT_SECRET")
	}
	if id == "" {
		return nil, errors.New("this build has no Google client, so it cannot sign in to Google")
	}
	return &oauth2.Config{
		ClientID: id, ClientSecret: secret, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{AuthURL: GoogleAuthURL, TokenURL: GoogleTokenURL, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:   scopes,
	}, nil
}

// --- the sign-in, kept ------------------------------------------------------------

// googleSecret is what is kept for a Google account: the refresh token
// and the permissions it carries.
type googleSecret struct {
	Refresh string   `json:"refresh"`
	Scopes  []string `json:"scopes"`
}

func googleKey(user string) string { return "google:" + strings.ToLower(user) }

func googleTokenFile(user string) string {
	return filepath.Join(account.Dir(), "google-"+strings.ToLower(user)+".token")
}

func loadGoogle(user string) (googleSecret, error) {
	raw, err := keyring.Get(Service, googleKey(user))
	if err != nil || raw == "" {
		fi, ferr := os.Stat(googleTokenFile(user))
		if ferr != nil {
			return googleSecret{}, fmt.Errorf("%w to Google as %s", ErrNotSignedIn, user)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return googleSecret{}, fmt.Errorf("%s can be read by others; chmod 600 it", googleTokenFile(user))
		}
		b, ferr := os.ReadFile(googleTokenFile(user))
		if ferr != nil {
			return googleSecret{}, ferr
		}
		raw = string(b)
	}
	var gs googleSecret
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &gs); err != nil || gs.Refresh == "" {
		return googleSecret{}, fmt.Errorf("the Google sign-in of %s is damaged; sign in again", user)
	}
	return gs, nil
}

// GoogleScopes are the permissions a Google account's sign-in carries.
func GoogleScopes(user string) []string {
	gs, err := loadGoogle(user)
	if err != nil {
		return nil
	}
	return gs.Scopes
}

// GoogleToken gives an access-token source for a Google account that
// carries the permissions need (else a *NeedScopeError); tokens renew by
// themselves.
func GoogleToken(user string, need ...string) (func(ctx context.Context) (string, error), error) {
	gs, err := loadGoogle(user)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, s := range need {
		if !slices.Contains(gs.Scopes, s) {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		return nil, &NeedScopeError{User: user, Missing: missing}
	}
	conf, err := oauthConfig("", gs.Scopes)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var src oauth2.TokenSource
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if src == nil {
			src = conf.TokenSource(context.WithoutCancel(ctx), &oauth2.Token{RefreshToken: gs.Refresh})
		}
		t, err := src.Token()
		if err != nil {
			var re *oauth2.RetrieveError
			if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
				return "", fmt.Errorf("%w: Google ended the sign-in of %s; sign in to Google again", ErrNotSignedIn, user)
			}
			return "", err
		}
		return t.AccessToken, nil
	}, nil
}

// --- signing in --------------------------------------------------------------------

// LoginGoogle opens Google's sign-in in the browser and waits for Google
// to send the browser back with a code, which it trades for the tokens.
// It asks for scopes and keeps every permission the account already gave
// (Google adds them up); a permission the person left unticked stops it.
func LoginGoogle(ctx context.Context, lio IO, scopes ...string) (account.Account, error) {
	fmt.Fprintln(lio.Out, "Sign in to Google")
	fmt.Fprintln(lio.Out)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return account.Account{}, err
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	want := append(append([]string{}, scopes...), identityScopes...)
	conf, err := oauthConfig(redirect, want)
	if err != nil {
		return account.Account{}, err
	}
	state := randomString()
	verifier := oauth2.GenerateVerifier()
	authURL := conf.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "consent select_account"),
		oauth2.SetAuthURLParam("include_granted_scopes", "true"))

	type result struct {
		code string
		err  error
	}
	got := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "This sign-in does not belong here.", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if e := q.Get("error"); e != "" {
			fmt.Fprint(w, signInPage("Not signed in", "Google said: "+e+". You can close this tab."))
			got <- result{err: fmt.Errorf("Google sign-in: %s", e)}
			return
		}
		fmt.Fprint(w, signInPage("Signed in", "You can close this tab and go back to the terminal."))
		got <- result{code: q.Get("code")}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	if lio.Open == nil || !lio.Open(authURL) {
		fmt.Fprintln(lio.Out, "Open this page to sign in to Google:")
		fmt.Fprintln(lio.Out, authURL)
	} else {
		fmt.Fprintf(lio.Out, "Google's sign-in is open in your browser: choose the account and allow %s.\n", lio.Tool)
	}
	for _, s := range scopes {
		fmt.Fprintf(lio.Out, "Tick \"%s\".\n", ScopeName(s))
	}
	fmt.Fprintln(lio.Out, "Waiting for the browser... (ctrl-c gives up)")

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var res result
	select {
	case res = <-got:
	case <-ctx.Done():
		return account.Account{}, errors.New("no answer from the browser in 10 minutes")
	}
	if res.err != nil {
		return account.Account{}, res.err
	}
	tok, err := conf.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return account.Account{}, fmt.Errorf("Google did not accept the sign-in: %v", err)
	}
	if tok.RefreshToken == "" {
		return account.Account{}, errors.New("Google gave no lasting sign-in; try again")
	}
	user := emailOf(tok)
	if user == "" {
		return account.Account{}, errors.New("Google did not say which account this is")
	}
	granted := strings.Fields(fmt.Sprint(tok.Extra("scope")))
	if len(granted) == 0 {
		granted = want // Google always says; a server that does not gave what was asked
	}
	for _, s := range scopes {
		if !slices.Contains(granted, s) {
			return account.Account{}, &NeedScopeError{User: user, Missing: []string{s}}
		}
	}
	sort.Strings(granted)
	raw, _ := json.Marshal(googleSecret{Refresh: tok.RefreshToken, Scopes: granted})
	where, err := keepSecret(lio, googleKey(user), string(raw), googleTokenFile(user), "Google sign-in")
	if err != nil {
		return account.Account{}, err
	}
	a := account.Account{Kind: account.Google, User: user}
	if err := account.Add(a); err != nil {
		return account.Account{}, err
	}
	fmt.Fprintf(lio.Out, "\nSigned in to Google as %s; the sign-in is in %s.\n", user, where)
	return a, nil
}

// emailOf reads the address from the ID token that came with the tokens
// (straight from Google's token endpoint, so its signature need not be
// checked here).
func emailOf(tok *oauth2.Token) string {
	id, _ := tok.Extra("id_token").(string)
	parts := strings.Split(id, ".")
	if len(parts) < 2 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	_ = json.Unmarshal(b, &claims)
	return claims.Email
}

func randomString() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func signInPage(title, text string) string {
	return `<!doctype html><meta charset="utf-8"><title>tui</title>
<body style="font-family:-apple-system,system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:90vh;color:#1d1d1f">
<div style="text-align:center"><h1 style="font-weight:600">` + title + `</h1><p>` + text + `</p></div></body>`
}

// --- moving a tool's own sign-ins over ---------------------------------------------

// Adopt brings an account a tool kept on its own (before the shared sign-in)
// into the shared list and keychain: an iCloud password, or a Google
// refresh token that carries scopes. The tool's own entry is removed once
// the shared one is in place. Nothing is printed.
func Adopt(oldService string, a account.Account, scopes []string) error {
	oldKey, key := a.User, strings.ToLower(a.User)
	if a.Kind == account.Google {
		oldKey, key = googleKey(a.User), googleKey(a.User)
	}
	if _, err := keyring.Get(Service, key); err != nil {
		if old, err := keyring.Get(oldService, oldKey); err == nil && old != "" {
			val := old
			if a.Kind == account.Google {
				raw, _ := json.Marshal(googleSecret{Refresh: old, Scopes: append(append([]string{}, scopes...), identityScopes...)})
				val = string(raw)
			}
			if err := keyring.Set(Service, key, val); err != nil {
				return err
			}
			_ = keyring.Delete(oldService, oldKey)
		}
	}
	return account.Add(a)
}
