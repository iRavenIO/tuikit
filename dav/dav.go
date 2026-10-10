package dav

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Package dav is a small WebDAV client for CalDAV (calendars) and CardDAV
// (contacts), made for iCloud and Google: discovery, incremental sync
// (sync-collection), fetching (calendar- and addressbook-multiget) and
// writing (PUT, DELETE with etags), signed in with a password (iCloud) or
// OAuth tokens (Google). The Authorization header is set on every request, because
// iCloud moves each account to its own pNN-caldav.icloud.com host and Go
// does not carry the header across such a redirect.

// UserAgent names the tool in every request; each tool sets its own
// ("caltui/1.2.0") when it starts.
var UserAgent = "tuikit"

type Client struct {
	base     string
	user     string
	password string
	http     *http.Client
	agent    string
	slots    chan struct{} // at most 4 requests at a time
	// Debug, when set, gets each request and answer (status, the headers
	// that explain a refusal or a move, the start of an error body), never
	// the password or the token. TUI_DEBUG=1 sets it to stderr.
	Debug io.Writer
	// token, when set, signs requests with an OAuth bearer token (Google)
	// instead of the user and password (iCloud).
	token func(ctx context.Context) (string, error)
}

// NewTokenClient is a client that signs in with OAuth tokens.
func NewTokenClient(base string, token func(ctx context.Context) (string, error)) *Client {
	c := NewClient(base, "", "")
	c.token = token
	return c
}

// SetTransport replaces how requests travel (tests: a network that is down).
func (c *Client) SetTransport(rt http.RoundTripper) { c.http.Transport = rt }

// Sign adds the login to a request.
func (c *Client) Sign(req *http.Request) error {
	if c.token == nil {
		req.SetBasicAuth(c.user, c.password)
		return nil
	}
	t, err := c.token(req.Context())
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+t)
	return nil
}

func NewClient(base, user, password string) *Client {
	c := &Client{base: base, user: user, password: password, agent: UserAgent,
		slots: make(chan struct{}, 4)}
	if os.Getenv("TUI_DEBUG") != "" {
		c.Debug = os.Stderr
	}
	c.http = &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return c.Sign(req) // also on another host
		},
	}
	return c
}

// Object is one .ics resource on the server.
type Object struct {
	Href string `json:"href"`
	ETag string `json:"etag"`
	Data string `json:"data,omitempty"`
}

// ErrAuth means the Apple ID or the app-specific password was refused.
var ErrAuth = errors.New("the server refused the login")

// ErrConflict means the event changed on the server since it was read.
var ErrConflict = errors.New("it was changed elsewhere; it has been read again")

// ErrSyncToken means the server no longer knows the sync token.
var ErrSyncToken = errors.New("sync token no longer valid")

func (c *Client) resolve(ref string) (string, error) { return ResolveAgainst(c.base, ref) }

// ResolveAgainst makes ref absolute against base. An href in an answer is
// relative to the host that gave it (the account's partition host), not to
// caldav.icloud.com.
func ResolveAgainst(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return b.ResolveReference(r).String(), nil
}

// do sends one request, with backoff on 429 and 503.
func (c *Client) Do(ctx context.Context, method, ref string, headers map[string]string, body string) (*http.Response, []byte, error) {
	u, err := c.resolve(ref)
	if err != nil {
		return nil, nil, err
	}
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	defer func() { <-c.slots }()

	wait := time.Second
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		if err := c.Sign(req); err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", c.agent)
		if body != "" && headers["Content-Type"] == "" {
			req.Header.Set("Content-Type", `application/xml; charset="utf-8"`)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			c.logf("%s %s: %v", method, u, err)
			return nil, nil, err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		c.logResponse(method, u, resp, data)
		if (resp.StatusCode == 429 || resp.StatusCode == 503) && try < 4 {
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s < 60 {
				wait = time.Duration(s) * time.Second
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			wait *= 2
			continue
		}
		if resp.StatusCode == 401 {
			return resp, data, ErrAuth
		}
		return resp, data, nil
	}
}

func (c *Client) logf(format string, args ...any) {
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, "debug: "+format+"\n", args...)
	}
}

// logResponse shows an answer: its status, the headers that explain a
// refusal or a move, and the start of an error body.
func (c *Client) logResponse(method, u string, resp *http.Response, data []byte) {
	if c.Debug == nil {
		return
	}
	c.logf("%s %s -> %s", method, u, resp.Status)
	if resp.Request != nil && resp.Request.URL.String() != u {
		c.logf("  (answered by %s after a redirect)", resp.Request.URL)
	}
	for k, v := range resp.Header {
		if k == "Www-Authenticate" || k == "Location" || strings.HasPrefix(k, "X-Apple") {
			c.logf("  %s: %s", k, strings.Join(v, ", "))
		}
	}
	if resp.StatusCode >= 300 && len(data) > 0 {
		c.logf("  body: %.400s", strings.TrimSpace(string(data)))
	}
}

// --- Multistatus ---------------------------------------------------------------

type Multistatus struct {
	Responses []Response `xml:"DAV: response"`
	SyncToken string     `xml:"DAV: sync-token"`
}

type Response struct {
	Href     string     `xml:"DAV: href"`
	Status   string     `xml:"DAV: status"`
	Propstat []Propstat `xml:"DAV: propstat"`
}

type Propstat struct {
	Status string `xml:"DAV: status"`
	Prop   Prop   `xml:"DAV: prop"`
}

type Prop struct {
	CurrentUserPrincipal HrefProp     `xml:"DAV: current-user-principal"`
	CalendarHomeSet      HrefProp     `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	AddressbookHomeSet   HrefProp     `xml:"urn:ietf:params:xml:ns:carddav addressbook-home-set"`
	DisplayName          string       `xml:"DAV: displayname"`
	ResourceType         ResourceType `xml:"DAV: resourcetype"`
	CTag                 string       `xml:"http://calendarserver.org/ns/ getctag"`
	SyncToken            string       `xml:"DAV: sync-token"`
	Color                string       `xml:"http://apple.com/ns/ical/ calendar-color"`
	Components           ComponentSet `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	ETag                 string       `xml:"DAV: getetag"`
	CalendarData         string       `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	AddressData          string       `xml:"urn:ietf:params:xml:ns:carddav address-data"`
}

type HrefProp struct {
	Href string `xml:"DAV: href"`
}

type ResourceType struct {
	Calendar    *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	Addressbook *struct{} `xml:"urn:ietf:params:xml:ns:carddav addressbook"`
}

type ComponentSet struct {
	Comps []struct {
		Name string `xml:"name,attr"`
	} `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

func (r Response) OK() (Prop, bool) {
	for _, ps := range r.Propstat {
		if strings.Contains(ps.Status, " 200") {
			return ps.Prop, true
		}
	}
	return Prop{}, false
}

func ParseMultistatus(data []byte) (Multistatus, error) {
	var ms Multistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return ms, fmt.Errorf("unreadable answer from the server: %v", err)
	}
	return ms, nil
}

func (c *Client) Propfind(ctx context.Context, ref, depth, props string) (Multistatus, error) {
	body := `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:card="urn:ietf:params:xml:ns:carddav" xmlns:cs="http://calendarserver.org/ns/" xmlns:a="http://apple.com/ns/ical/"><d:prop>` + props + `</d:prop></d:propfind>`
	resp, data, err := c.Do(ctx, "PROPFIND", ref, map[string]string{"Depth": depth}, body)
	if err != nil {
		return Multistatus{}, err
	}
	if resp.StatusCode != 207 {
		return Multistatus{}, fmt.Errorf("PROPFIND %s: HTTP %d", ref, resp.StatusCode)
	}
	return ParseMultistatus(data)
}

// --- discovery -----------------------------------------------------------------

// Kind is what a collection holds: events or contacts.
type Kind int

const (
	Calendars Kind = iota
	Addressbooks
)

// Discover finds the home of a kind of collection: the principal, then its
// home set (on the account's own host, which iCloud chooses). The result
// is absolute.
func (c *Client) Discover(ctx context.Context, kind Kind) (string, error) {
	ms, err := c.Propfind(ctx, "", "0", "<d:current-user-principal/>")
	if err != nil {
		return "", err
	}
	principal := ""
	for _, r := range ms.Responses {
		if p, ok := r.OK(); ok && p.CurrentUserPrincipal.Href != "" {
			principal = p.CurrentUserPrincipal.Href
		}
	}
	if principal == "" {
		return "", errors.New("the server did not say who you are (no current-user-principal)")
	}
	prop := "<c:calendar-home-set/>"
	if kind == Addressbooks {
		prop = "<card:addressbook-home-set/>"
	}
	ms, err = c.Propfind(ctx, principal, "0", prop)
	if err != nil {
		return "", err
	}
	for _, r := range ms.Responses {
		p, ok := r.OK()
		if !ok {
			continue
		}
		home := p.CalendarHomeSet.Href
		if kind == Addressbooks {
			home = p.AddressbookHomeSet.Href
		}
		if home != "" {
			pu, _ := c.resolve(principal)
			return ResolveAgainst(pu, home)
		}
	}
	return "", errors.New("the server has no home for you here")
}

// normColor turns Apple's #RRGGBBAA (or #RRGGBB) into #RRGGBB.

// --- reading -------------------------------------------------------------------

// SyncResult is what changed in a calendar since a sync token.
type SyncResult struct {
	Changed []Object // href and etag; data is fetched with MultiGet
	Deleted []string // hrefs
	Token   string
}

// Sync asks what changed since token ("" for everything).
func (c *Client) Sync(ctx context.Context, cal string, token string) (SyncResult, error) {
	body := `<?xml version="1.0" encoding="utf-8"?>
<d:sync-collection xmlns:d="DAV:"><d:sync-token>` + XMLEscape(token) + `</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`
	resp, data, err := c.Do(ctx, "REPORT", cal, nil, body)
	if err != nil {
		return SyncResult{}, err
	}
	if token == "" && resp.StatusCode == 400 {
		// Google takes no sync without a token: list the collection and
		// take the token from the listing; later syncs use it.
		return c.listAll(ctx, cal)
	}
	if resp.StatusCode == 403 || resp.StatusCode == 409 || (resp.StatusCode == 400 && token != "") {
		return SyncResult{}, ErrSyncToken
	}
	if resp.StatusCode != 207 {
		return SyncResult{}, fmt.Errorf("sync %s: HTTP %d", cal, resp.StatusCode)
	}
	ms, err := ParseMultistatus(data)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{Token: ms.SyncToken}
	calPath := PathOf(cal)
	for _, r := range ms.Responses {
		href, _ := ResolveAgainst(cal, r.Href)
		if PathOf(href) == calPath {
			continue // the collection itself
		}
		if strings.Contains(r.Status, " 404") {
			res.Deleted = append(res.Deleted, href)
			continue
		}
		if p, ok := r.OK(); ok {
			res.Changed = append(res.Changed, Object{Href: href, ETag: p.ETag})
		}
	}
	return res, nil
}

// listAll is a full sync by listing: every object with its etag, and the
// collection's sync token.
func (c *Client) listAll(ctx context.Context, cal string) (SyncResult, error) {
	ms, err := c.Propfind(ctx, cal, "1", "<d:getetag/><d:sync-token/>")
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{}
	calPath := PathOf(cal)
	for _, r := range ms.Responses {
		p, ok := r.OK()
		if !ok {
			continue
		}
		href, _ := ResolveAgainst(cal, r.Href)
		if PathOf(href) == calPath {
			res.Token = p.SyncToken
			continue
		}
		if p.ETag != "" {
			res.Changed = append(res.Changed, Object{Href: href, ETag: p.ETag})
		}
	}
	if res.Token == "" {
		return SyncResult{}, errors.New("the server gave no sync token for " + cal)
	}
	return res, nil
}

// MultiGet fetches the given objects of a calendar, at most 50 at a time.
func (c *Client) MultiGet(ctx context.Context, cal string, hrefs []string, kind Kind) ([]Object, error) {
	var out []Object
	for len(hrefs) > 0 {
		n := min(50, len(hrefs))
		batch := hrefs[:n]
		hrefs = hrefs[n:]
		report, ns, dataProp := "c:calendar-multiget", `xmlns:c="urn:ietf:params:xml:ns:caldav"`, "<c:calendar-data/>"
		if kind == Addressbooks {
			report, ns, dataProp = "card:addressbook-multiget", `xmlns:card="urn:ietf:params:xml:ns:carddav"`, "<card:address-data/>"
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?>
<` + report + ` xmlns:d="DAV:" ` + ns + `><d:prop><d:getetag/>` + dataProp + `</d:prop>`)
		for _, h := range batch {
			b.WriteString("<d:href>" + XMLEscape(PathOf(h)) + "</d:href>")
		}
		b.WriteString("</" + report + ">")
		resp, data, err := c.Do(ctx, "REPORT", cal, map[string]string{"Depth": "1"}, b.String())
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 207 {
			return nil, fmt.Errorf("multiget %s: HTTP %d", cal, resp.StatusCode)
		}
		ms, err := ParseMultistatus(data)
		if err != nil {
			return nil, err
		}
		for _, r := range ms.Responses {
			p, ok := r.OK()
			if !ok {
				continue
			}
			data := p.CalendarData
			if kind == Addressbooks {
				data = p.AddressData
			}
			if data != "" {
				href, _ := ResolveAgainst(cal, r.Href)
				out = append(out, Object{Href: href, ETag: p.ETag, Data: data})
			}
		}
	}
	return out, nil
}

// --- writing -------------------------------------------------------------------

// Put stores an event. With etag "" it must be new (If-None-Match: *);
// otherwise it replaces exactly that version (If-Match). It returns the
// new etag when the server gives one.
func (c *Client) Put(ctx context.Context, href, data, etag string, kind Kind) (string, error) {
	h := map[string]string{"Content-Type": "text/calendar; charset=utf-8"}
	if kind == Addressbooks {
		h["Content-Type"] = "text/vcard; charset=utf-8"
	}
	if etag == "" {
		h["If-None-Match"] = "*"
	} else {
		h["If-Match"] = etag
	}
	resp, _, err := c.Do(ctx, "PUT", href, h, data)
	if err != nil {
		return "", err
	}
	switch {
	case resp.StatusCode == 412:
		return "", ErrConflict
	case resp.StatusCode/100 != 2:
		return "", fmt.Errorf("saving: HTTP %d", resp.StatusCode)
	}
	return resp.Header.Get("ETag"), nil
}

// Delete removes an event, if it is still the version with etag.
func (c *Client) Delete(ctx context.Context, href, etag string) error {
	h := map[string]string{}
	if etag != "" {
		h["If-Match"] = etag
	}
	resp, _, err := c.Do(ctx, "DELETE", href, h, "")
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == 412:
		return ErrConflict
	case resp.StatusCode == 404:
		return nil // already gone
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("deleting: HTTP %d", resp.StatusCode)
	}
	return nil
}

func PathOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return strings.TrimSuffix(p.Path, "/")
}

func XMLEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// StatusError is an HTTP answer that was not what was asked for.
type StatusError struct {
	Code            int
	WWWAuthenticate string
	Body            string
}

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

// GetJSON fetches a JSON document (Google's APIs) with the client's
// sign-in: ErrAuth on 401, a *StatusError on any other refusal.
func (c *Client) GetJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	if err := c.Sign(req); err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.agent)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	c.logResponse("GET", u, resp, data)
	switch {
	case resp.StatusCode == 401:
		return ErrAuth
	case resp.StatusCode != 200:
		return &StatusError{Code: resp.StatusCode, WWWAuthenticate: resp.Header.Get("Www-Authenticate"), Body: string(data)}
	}
	return json.Unmarshal(data, v)
}
