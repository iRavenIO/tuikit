package approve

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A change a tool makes for an agent (moving or deleting mail, adding or
// changing a calendar event or a contact, ignoring a chat) needs Kousha's yes to the
// exact change. The question is a summary he can read and, after it, the
// keys that make it exact:
//
//	Move 3 mails (Lunch from Bob, 2 more) to Archive [1a2b3c4d 5e6f7a8b 9c0d1e2f to=archive]?
//
// A key with "=" says how (where to, which flag); the others are the IDs
// of what it is done to. The tool builds the same Action from what it is
// about to do, and the yes fits only when the keys are the same.

// The kinds of action, found from the start of the summary.
const (
	KindMailMove   = "mail-move"
	KindMailDelete = "mail-delete"
	KindMailMark   = "mail-mark"
	KindCalAdd     = "cal-add"
	KindCalEdit    = "cal-edit"
	KindCalDelete  = "cal-delete"
	KindChatIgnore = "chat-ignore"
	KindConAdd     = "contact-add"
	KindConEdit    = "contact-edit"
	KindConDelete  = "contact-delete"
)

var kindPrefixes = []struct{ prefix, kind string }{
	{"Delete calendar event", KindCalDelete},
	{"Change calendar event", KindCalEdit},
	{"Add to calendar", KindCalAdd},
	{"Delete contact", KindConDelete},
	{"Change contact", KindConEdit},
	{"Add contact", KindConAdd},
	{"Move ", KindMailMove},
	{"Archive ", KindMailMove},
	{"Delete ", KindMailDelete},
	{"Mark ", KindMailMark},
	{"Ignore ", KindChatIgnore},
	{"Stop ignoring ", KindChatIgnore},
}

// Action is one change a tool is about to make, or the one a question
// approves.
type Action struct {
	Kind    string
	Summary string
	Keys    []string
	Loose   bool // a guard that cannot know every key: each key it has must be in the yes
}

var actionRe = regexp.MustCompile(`(?s)^\s*(.*) \[([^\[\]]*)\]\??\s*$`)

func key(k string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '[' || r == ']' || r == '?' || r == '\n' || r == '\t' {
			return '_'
		}
		return r
	}, k)
}

// Digest is a short checksum of parts, for a key that stands for a long list.
func Digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

// Question is the question Kousha is asked for this action.
func (a Action) Question() string {
	var keys []string
	for _, k := range a.Keys {
		keys = append(keys, key(k))
	}
	sort.Strings(keys)
	return strings.Join(strings.Fields(a.Summary), " ") + " [" + strings.Join(keys, " ") + "]?"
}

// ParseAction reads what an action question approves.
func ParseAction(q string) (Action, bool) {
	m := actionRe.FindStringSubmatch(q)
	if m == nil {
		return Action{}, false
	}
	for _, p := range kindPrefixes {
		if strings.HasPrefix(m[1], p.prefix) {
			return Action{Kind: p.kind, Summary: m[1], Keys: strings.Fields(m[2])}, true
		}
	}
	return Action{}, false
}

func (a Action) fits(q string) bool {
	b, ok := ParseAction(q)
	if !ok || b.Kind != a.Kind {
		return false
	}
	var want []string
	for _, k := range a.Keys {
		want = append(want, key(k))
	}
	sort.Strings(want)
	if !a.Loose {
		sort.Strings(b.Keys)
		return len(want) > 0 && sameList(want, b.Keys)
	}
	for _, k := range want {
		found := false
		for _, o := range b.Keys {
			if strings.EqualFold(o, k) || (!strings.Contains(k, "=") && !strings.Contains(o, "=") && sameID(o, k)) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// UIDMoveAction is a move of mails by their UIDs (mailtui uidmove, and
// susu's archive batches, which ask Kousha before they run it).
func UIDMoveAction(account, mailbox, to string, uids []uint32) Action {
	sorted := append([]uint32{}, uids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var list []string
	for _, u := range sorted {
		list = append(list, strconv.FormatUint(uint64(u), 10))
	}
	account, mailbox, to = strings.ToLower(account), strings.ToLower(mailbox), strings.ToLower(to)
	return Action{Kind: KindMailMove,
		Summary: fmt.Sprintf("Move %d mails from %s %s to %s", len(uids), account, mailbox, to),
		Keys:    []string{"account=" + account, "from=" + mailbox, "to=" + to, "uids=" + Digest(list...)}}
}

// IgnoreAction is ignoring (cmd "ignore") or unignoring (cmd "unignore") a
// chat in msgtui; what is ignored is never given to susu.
func IgnoreAction(cmd, chat, service string) Action {
	summary := "Ignore the chat with " + Plain(chat)
	if cmd == "unignore" {
		summary = "Stop ignoring the chat with " + Plain(chat)
	}
	service = strings.ToLower(strings.TrimSpace(service))
	if service != "" {
		summary += " on " + Plain(service)
	}
	return Action{Kind: KindChatIgnore, Summary: summary,
		Keys: []string{"chat=" + strings.ToLower(strings.TrimSpace(chat)), "service=" + service, "do=" + cmd}}
}

// HasAction reports whether a fresh yes covers this action, without using
// it up (a guard in front of the tool).
func HasAction(a Action) bool { return find(a.fits, false) }

// TakeAction uses up the fresh yes for this action; false when there is none.
func TakeAction(a Action) bool { return find(a.fits, true) }
