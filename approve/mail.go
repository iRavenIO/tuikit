package approve

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// A mail goes out only with Kousha's yes to the whole of it: who gets it
// (to, cc, bcc), the files that go with it, the mail it answers or passes
// on, and its words. The question he sees names them all:
//
//	Send by mail to alice@x.com, with report.pdf (3fa9c1d2): TEXT?
//	Reply to Bob's mail 'Lunch' (1a2b3c4d) to bob@x.com: TEXT?
//	Forward Bob's mail 'Lunch' (1a2b3c4d) to carol@y.com; cc dan@y.com: TEXT?

// The verbs of a mail question.
const (
	MailSend    = "send"
	MailReply   = "reply"
	MailForward = "forward"
)

// Mail is one mail a tool is about to send, or the one a question approves.
type Mail struct {
	Verb        string
	Ref         string   // reply and forward: the ID of the mail it answers or passes on
	From        string   // shown in the question only: the name on that mail
	Subject     string   // shown in the question only
	To, Cc, Bcc []string // addresses
	Files       []string // FileLabel of each attachment
	Text        string
	Loose       bool // a guard that cannot know the recipients and files yet: only verb, ID and words are compared
}

var (
	mailRe = regexp.MustCompile(`(?s)^\s*Send by mail to ` + mailTail)
	passRe = regexp.MustCompile(`(?s)^\s*(Reply to|Forward) (.*?)'s mail '(.*)' \(([0-9A-Za-z]{10,})\) to ` + mailTail)
)

// mailTail is the part after "to " in every mail question.
const mailTail = `([^;:]+?)(?:; cc ([^;:]+?))?(?:; bcc ([^;:]+?))?(?:, with ([^:]+?))?:\s*(.*?)\??\s*$`

// Email is the lower case address of "Name <a@b>" or "a@b".
func Email(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '<'); i >= 0 {
		if j := strings.IndexByte(s[i:], '>'); j > 0 {
			s = s[i+1 : i+j]
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// plain makes a name or subject safe to show inside a question.
func plain(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("'", "’", ":", " -", ";", ",", "(", "[", ")", "]").Replace(s)
}

// Plain makes a name or subject safe to show inside a question.
func Plain(s string) string { return plain(s) }

func emails(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range list {
		for _, p := range strings.Split(a, ",") {
			if e := Email(p); e != "" && !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	sort.Strings(out)
	return out
}

// FileLabel names an attachment with the start of its checksum (64 bits,
// too many to forge a match), so a file swapped after the yes is another
// file: "report.pdf (3fa9c1d2e4b5a697)".
func FileLabel(path string) string {
	name := strings.NewReplacer(",", "_", ";", "_", ":", "_", "(", "_", ")", "_").Replace(filepath.Base(path))
	sum := "unreadable"
	if f, err := os.Open(path); err == nil {
		h := sha256.New()
		if _, err := io.Copy(h, f); err == nil {
			sum = hex.EncodeToString(h.Sum(nil))[:16]
		}
		f.Close()
	}
	return name + " (" + sum + ")"
}

// Question is the question Kousha is asked for this mail.
func (m Mail) Question() string {
	rc := strings.Join(emails(m.To), ", ")
	if cc := emails(m.Cc); len(cc) > 0 {
		rc += "; cc " + strings.Join(cc, ", ")
	}
	if bcc := emails(m.Bcc); len(bcc) > 0 {
		rc += "; bcc " + strings.Join(bcc, ", ")
	}
	if len(m.Files) > 0 {
		files := append([]string{}, m.Files...)
		sort.Strings(files)
		rc += ", with " + strings.Join(files, ", ")
	}
	head := "Send by mail to "
	switch m.Verb {
	case MailReply, MailForward:
		verb := "Forward"
		if m.Verb == MailReply {
			verb = "Reply to"
		}
		head = verb + " " + plain(m.From) + "'s mail '" + plain(m.Subject) + "' (" + m.Ref + ") to "
	}
	return head + rc + ": " + m.Text + "?"
}

// ParseMail reads what a mail question approves.
func ParseMail(q string) (Mail, bool) {
	if m := mailRe.FindStringSubmatch(q); m != nil {
		return fromMatch(MailSend, "", m[1:]), true
	}
	if m := passRe.FindStringSubmatch(q); m != nil {
		verb := MailForward
		if m[1] == "Reply to" {
			verb = MailReply
		}
		out := fromMatch(verb, m[4], m[5:])
		out.From, out.Subject = m[2], m[3]
		return out, true
	}
	return Mail{}, false
}

func fromMatch(verb, ref string, g []string) Mail {
	m := Mail{Verb: verb, Ref: ref, To: emails([]string{g[0]}), Cc: emails([]string{g[1]}), Bcc: emails([]string{g[2]}), Text: g[4]}
	if g[3] != "" {
		for _, f := range strings.Split(g[3], ", ") {
			m.Files = append(m.Files, strings.TrimSpace(f))
		}
		sort.Strings(m.Files)
	}
	return m
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// IDLen is the length of a mail's short ID (mailtui's): a yes names one
// mail by its whole short ID, never by the start of it (four characters
// could name another mail).
const IDLen = 10

// sameID: two IDs of one mail: the whole short ID, or a longer form of it.
func sameID(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return len(a) >= IDLen && len(b) >= IDLen && a[:IDLen] == b[:IDLen]
}

func (m Mail) fits(q string) bool {
	a, ok := ParseMail(q)
	if !ok || a.Verb != m.Verb || Normalize(m.Text) == "" || Normalize(a.Text) != Normalize(m.Text) {
		return false
	}
	if m.Verb != MailSend && !sameID(a.Ref, m.Ref) {
		return false
	}
	if m.Loose {
		return true
	}
	if m.Verb != MailSend && m.Subject != "" && Normalize(plain(m.Subject)) != Normalize(a.Subject) {
		return false // the mail he said yes to answering is the one with that subject
	}
	files := append([]string{}, m.Files...)
	sort.Strings(files)
	return sameList(a.To, emails(m.To)) && sameList(a.Cc, emails(m.Cc)) && sameList(a.Bcc, emails(m.Bcc)) && sameList(a.Files, files)
}

// HasMail reports whether a fresh yes covers this mail, without using it up
// (a guard in front of the tool).
func HasMail(m Mail) bool { return find(m.fits, false) }

// TakeMail uses up the fresh yes for this mail; false when there is none.
func TakeMail(m Mail) bool { return find(m.fits, true) }
