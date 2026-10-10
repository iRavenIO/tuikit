// Package davtest is a small in-memory CalDAV and CardDAV server for the
// tools' tests: discovery (principal, calendar and address book homes),
// collection listing, sync-collection with tokens, multiget, PUT and
// DELETE with etags, and Basic or Bearer sign-in.
package davtest

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Server is the fake. Collections live under /home/ID/.
type Server struct {
	*httptest.Server
	User, Pass string // Basic sign-in (when Token is "")
	Token      string // Bearer sign-in

	mu          sync.Mutex
	version     int
	collections map[string]*collection
	order       []string
	RejectToken bool // the next sync-collection is refused (403)
	NeedToken   bool // a sync-collection without a token is refused (400), as Google does
}

type collection struct {
	name, color string
	contacts    bool
	objects     map[string]*object // by name
	deleted     map[string]int     // name -> version it was deleted at
}

type object struct {
	data    string
	version int
}

// New starts a server with Basic sign-in.
func New(t *testing.T, user, pass string) *Server {
	s := &Server{User: user, Pass: pass, collections: map[string]*collection{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// AddCollection adds a calendar (contacts false) or an address book.
func (s *Server) AddCollection(id, name, color string, contacts bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collections[id] = &collection{name: name, color: color, contacts: contacts,
		objects: map[string]*object{}, deleted: map[string]int{}}
	s.order = append(s.order, id)
}

// Href is a collection's full address.
func (s *Server) Href(id string) string { return s.URL + "/home/" + id + "/" }

// Put stores an object as if another device had (no etag check).
func (s *Server) Put(id, name, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version++
	s.collections[id].objects[name] = &object{data: data, version: s.version}
}

// Objects are a collection's object names and data.
func (s *Server) Objects(id string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for n, o := range s.collections[id].objects {
		out[n] = o.data
	}
	return out
}

func etag(o *object) string { return `"v` + strconv.Itoa(o.version) + `"` }

func (s *Server) authed(r *http.Request) bool {
	if s.Token != "" {
		return r.Header.Get("Authorization") == "Bearer "+s.Token
	}
	u, p, ok := r.BasicAuth()
	return ok && u == s.User && p == s.Pass
}

func ms(body string) string {
	return `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:card="urn:ietf:params:xml:ns:carddav" xmlns:cs="http://calendarserver.org/ns/" xmlns:a="http://apple.com/ns/ical/">` + body + `</d:multistatus>`
}

func ok(href, props string) string {
	return `<d:response><d:href>` + href + `</d:href><d:propstat><d:prop>` + props + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
}

var hrefRe = regexp.MustCompile(`<d:href>([^<]+)</d:href>`)

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if !s.authed(r) {
		w.WriteHeader(401)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // home ID [name]
	switch {
	case r.Method == "PROPFIND" && (r.URL.Path == "/" || r.URL.Path == "/principal/"):
		w.WriteHeader(207)
		fmt.Fprint(w, ms(ok(r.URL.Path, `<d:current-user-principal><d:href>/principal/</d:href></d:current-user-principal>`+
			`<c:calendar-home-set><d:href>/home/</d:href></c:calendar-home-set>`+
			`<card:addressbook-home-set><d:href>/home/</d:href></card:addressbook-home-set>`)))
	case r.Method == "PROPFIND" && r.URL.Path == "/home/":
		var b strings.Builder
		b.WriteString(ok("/home/", `<d:resourcetype><d:collection/></d:resourcetype>`))
		for _, id := range s.order {
			c := s.collections[id]
			kind := `<c:calendar/>`
			if c.contacts {
				kind = `<card:addressbook/>`
			}
			b.WriteString(ok("/home/"+id+"/", `<d:displayname>`+html.EscapeString(c.name)+`</d:displayname>`+
				`<d:resourcetype><d:collection/>`+kind+`</d:resourcetype><cs:getctag>ct`+strconv.Itoa(s.version)+`</cs:getctag>`+
				`<d:sync-token>tk`+strconv.Itoa(s.version)+`</d:sync-token><a:calendar-color>`+c.color+`</a:calendar-color>`+
				`<c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set>`))
		}
		w.WriteHeader(207)
		fmt.Fprint(w, ms(b.String()))
	case r.Method == "PROPFIND" && len(parts) == 2 && s.collections[parts[1]] != nil:
		var b strings.Builder
		b.WriteString(ok(r.URL.Path, `<cs:getctag>ct`+strconv.Itoa(s.version)+`</cs:getctag><d:sync-token>tk`+strconv.Itoa(s.version)+`</d:sync-token>`))
		if r.Header.Get("Depth") == "1" {
			for n, o := range s.collections[parts[1]].objects {
				b.WriteString(ok(r.URL.Path+n, `<d:getetag>`+etag(o)+`</d:getetag>`))
			}
		}
		w.WriteHeader(207)
		fmt.Fprint(w, ms(b.String()))
	case r.Method == "REPORT" && strings.Contains(string(body), "sync-collection") && len(parts) == 2:
		if s.RejectToken {
			s.RejectToken = false
			w.WriteHeader(403)
			return
		}
		c := s.collections[parts[1]]
		since := -1
		if m := regexp.MustCompile(`<d:sync-token>tk(\d+)</d:sync-token>`).FindStringSubmatch(string(body)); m != nil {
			since, _ = strconv.Atoi(m[1])
		}
		if since < 0 && s.NeedToken {
			w.WriteHeader(400)
			return
		}
		var names []string
		for n := range c.objects {
			names = append(names, n)
		}
		sort.Strings(names)
		var b strings.Builder
		for _, n := range names {
			if o := c.objects[n]; o.version > since {
				b.WriteString(ok("/home/"+parts[1]+"/"+n, `<d:getetag>`+etag(o)+`</d:getetag>`))
			}
		}
		for n, v := range c.deleted {
			if since >= 0 && v > since {
				b.WriteString(`<d:response><d:href>/home/` + parts[1] + `/` + n + `</d:href><d:status>HTTP/1.1 404 Not Found</d:status></d:response>`)
			}
		}
		w.WriteHeader(207)
		fmt.Fprint(w, ms(b.String()+`<d:sync-token>tk`+strconv.Itoa(s.version)+`</d:sync-token>`))
	case r.Method == "REPORT" && strings.Contains(string(body), "multiget") && len(parts) == 2:
		c := s.collections[parts[1]]
		data := "c:calendar-data"
		if c.contacts {
			data = "card:address-data"
		}
		var b strings.Builder
		for _, m := range hrefRe.FindAllStringSubmatch(string(body), -1) {
			n := m[1][strings.LastIndex(m[1], "/")+1:]
			if o, found := c.objects[n]; found {
				b.WriteString(ok(m[1], `<d:getetag>`+etag(o)+`</d:getetag><`+data+`>`+html.EscapeString(o.data)+`</`+data+`>`))
			}
		}
		w.WriteHeader(207)
		fmt.Fprint(w, ms(b.String()))
	case r.Method == "PUT" && len(parts) == 3 && s.collections[parts[1]] != nil:
		c := s.collections[parts[1]]
		cur, exists := c.objects[parts[2]]
		if (r.Header.Get("If-None-Match") == "*" && exists) || (r.Header.Get("If-Match") != "" && (!exists || etag(cur) != r.Header.Get("If-Match"))) {
			w.WriteHeader(412)
			return
		}
		s.version++
		o := &object{data: string(body), version: s.version}
		c.objects[parts[2]] = o
		delete(c.deleted, parts[2])
		w.Header().Set("ETag", etag(o))
		w.WriteHeader(201)
	case r.Method == "DELETE" && len(parts) == 3 && s.collections[parts[1]] != nil:
		c := s.collections[parts[1]]
		cur, exists := c.objects[parts[2]]
		if !exists {
			w.WriteHeader(404)
			return
		}
		if m := r.Header.Get("If-Match"); m != "" && m != etag(cur) {
			w.WriteHeader(412)
			return
		}
		s.version++
		delete(c.objects, parts[2])
		c.deleted[parts[2]] = s.version
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}
