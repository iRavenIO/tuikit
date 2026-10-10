package auth

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
	"gitlab.com/koushamad/tuikit/account"
)

const testUser, testPass = "me@example.com", "abcd-efgh-ijkl-mnop"

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TUI_PASSWORD", "")
	keyring.MockInit()
}

// fakeICloud answers just enough CalDAV discovery to check a login.
func fakeICloud(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != testUser || p != testPass {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(207)
		fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/</d:href><d:propstat><d:prop>
			<d:current-user-principal><d:href>/1/principal/</d:href></d:current-user-principal>
			<c:calendar-home-set><d:href>/1/calendars/</d:href></c:calendar-home-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	}))
	t.Cleanup(srv.Close)
	old := ICloudCalDAV
	ICloudCalDAV = srv.URL + "/"
	t.Cleanup(func() { ICloudCalDAV = old })
}

func lio(input, pass string) (IO, *strings.Builder) {
	var out strings.Builder
	return IO{Tool: "testtui", In: bufio.NewReader(strings.NewReader(input)), Out: &out, Keychain: true,
		Secret: func(func() (string, bool)) (string, error) { return pass, nil }}, &out
}

func TestICloudLoginAndPassword(t *testing.T) {
	isolate(t)
	fakeICloud(t)
	l, _ := lio(testUser+"\ny\ny\ny\n", "wrong")
	if _, err := LoginICloud(context.Background(), l); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("a wrong password: %v", err)
	}
	if list, _, _ := account.Load(); len(list) != 0 {
		t.Fatal("a refused login must add nothing")
	}
	l, out := lio(testUser+"\n", testPass)
	a, err := LoginICloud(context.Background(), l)
	if err != nil || a.ID() != "icloud:me@example.com" || strings.Contains(out.String(), testPass) ||
		!strings.Contains(out.String(), "testtui needs an app-specific password") {
		t.Fatalf("login: %v\n%s", err, out.String())
	}
	if pw, src, err := Password(testUser); err != nil || pw != testPass || src != "keychain" {
		t.Fatalf("password: %v %s", err, src)
	}
	if err := Forget(a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Password(testUser); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("after forget: %v", err)
	}
}

func TestPasswordSources(t *testing.T) {
	isolate(t)
	account.Add(account.Account{Kind: account.ICloud, User: "first@example.com"})
	account.Add(account.Account{Kind: account.ICloud, User: "second@example.com"})
	t.Setenv("TUI_PASSWORD", "from-env")
	if pw, src, _ := Password("first@example.com"); pw != "from-env" || src != "TUI_PASSWORD" {
		t.Fatalf("env for the first: %s", src)
	}
	if _, _, err := Password("second@example.com"); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("env is only the first account's: %v", err)
	}
	account.SetPasswordCommand("printf 'from-command\\n'")
	if pw, src, _ := Password("first@example.com"); pw != "from-command" || src != "password_command" {
		t.Fatalf("password_command: %q %s", pw, src)
	}
	keyring.Set(Service, "second@example.com", "from-keychain")
	if pw, _, _ := Password("second@example.com"); pw != "from-keychain" {
		t.Fatal("the second account's keychain entry")
	}
}

// fakeGoogle is Google's token endpoint; the person ticks granted.
type fakeGoogle struct {
	srv     *httptest.Server
	granted []string
	refresh string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{refresh: "refresh-1"}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		res := map[string]any{"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600}
		if r.Form.Get("grant_type") == "authorization_code" {
			claims, _ := json.Marshal(map[string]string{"email": "me@gmail.com"})
			res["refresh_token"] = g.refresh
			res["id_token"] = "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
			res["scope"] = strings.Join(g.granted, " ")
		} else if r.Form.Get("refresh_token") != g.refresh {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	}))
	t.Cleanup(g.srv.Close)
	oldA, oldT := GoogleAuthURL, GoogleTokenURL
	GoogleAuthURL, GoogleTokenURL = g.srv.URL+"/auth", g.srv.URL+"/token"
	t.Cleanup(func() { GoogleAuthURL, GoogleTokenURL = oldA, oldT })
	t.Setenv("TUI_GOOGLE_CLIENT_ID", "id")
	t.Setenv("TUI_GOOGLE_CLIENT_SECRET", "secret")
	return g
}

// browser is the person: Google sends the browser straight back.
func browser(t *testing.T) func(string) bool {
	return func(authURL string) bool {
		u, _ := url.Parse(authURL)
		q := u.Query()
		if q.Get("include_granted_scopes") != "true" || q.Get("code_challenge_method") != "S256" {
			t.Errorf("sign-in asked: %v", q)
		}
		go func() {
			if resp, err := http.Get(q.Get("redirect_uri") + "?code=c&state=" + url.QueryEscape(q.Get("state"))); err == nil {
				resp.Body.Close()
			}
		}()
		return true
	}
}

func TestGoogleScopesAddUp(t *testing.T) {
	isolate(t)
	g := newFakeGoogle(t)
	l, _ := lio("", "")
	l.Open = browser(t)

	// The calendar box left empty: nothing is kept.
	g.granted = []string{"openid", "email"}
	var need *NeedScopeError
	if _, err := LoginGoogle(context.Background(), l, ScopeCalendar); !errors.As(err, &need) {
		t.Fatalf("an unticked permission: %v", err)
	}
	if list, _, _ := account.Load(); len(list) != 0 {
		t.Fatal("nothing must be added")
	}

	g.granted = []string{"openid", "email", ScopeCalendar}
	if _, err := LoginGoogle(context.Background(), l, ScopeCalendar); err != nil {
		t.Fatal(err)
	}
	if _, err := GoogleToken("me@gmail.com", ScopeCalendar); err != nil {
		t.Fatalf("calendar: %v", err)
	}
	// Contacts are asked for later: until then the token says what is missing.
	if _, err := GoogleToken("me@gmail.com", ScopeContacts); !errors.As(err, &need) || !strings.Contains(err.Error(), "contacts") {
		t.Fatalf("contacts not yet: %v", err)
	}
	g.granted = []string{"openid", "email", ScopeCalendar, ScopeContacts}
	if _, err := LoginGoogle(context.Background(), l, ScopeContacts); err != nil {
		t.Fatal(err)
	}
	tok, err := GoogleToken("me@gmail.com", ScopeCalendar, ScopeContacts)
	if err != nil {
		t.Fatalf("both: %v", err)
	}
	if at, err := tok(context.Background()); err != nil || at != "access-1" {
		t.Fatalf("token: %q %v", at, err)
	}
	// Google ends the sign-in.
	g.refresh = "refresh-2"
	tok, _ = GoogleToken("me@gmail.com", ScopeCalendar)
	if _, err := tok(context.Background()); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("an ended sign-in: %v", err)
	}
}

func TestAdopt(t *testing.T) {
	isolate(t)
	keyring.Set("caltui", "Me@iCloud.com", "pw")
	keyring.Set("caltui", "google:me@gmail.com", "refresh-old")
	if err := Adopt("caltui", account.Account{Kind: account.ICloud, User: "Me@iCloud.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Adopt("caltui", account.Account{Kind: account.Google, User: "me@gmail.com"}, []string{ScopeCalendar}); err != nil {
		t.Fatal(err)
	}
	if pw, _, err := Password("me@icloud.com"); err != nil || pw != "pw" {
		t.Fatalf("adopted password: %v", err)
	}
	if s := GoogleScopes("me@gmail.com"); len(s) == 0 || s[0] != ScopeCalendar {
		t.Fatalf("adopted scopes: %v", s)
	}
	if _, err := keyring.Get("caltui", "google:me@gmail.com"); err == nil {
		t.Fatal("the old entry should go")
	}
	if list, _, _ := account.Load(); len(list) != 2 {
		t.Fatalf("accounts: %v", list)
	}
}
