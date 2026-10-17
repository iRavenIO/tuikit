// Package approve is Kousha's yes for a send or a change. susu keeps each
// yes he gives in its window to a send question ("Send to NAME on SERVICE:
// TEXT?", a mail, see Mail) or an action question (see Action) for a short
// while, in its state folder. A tool that sends or changes something
// (msgtui, mailtui, caltui) asks Take before it does so for a Claude Code
// agent: without a fresh yes for that exact thing, nothing happens. Each
// yes is good for once.
package approve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// For is how long a yes holds.
const For = 15 * time.Minute

type approval struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	Used bool      `json:"used,omitempty"`
}

// Path is susu's approvals file: $SUSU_HOME, else $XDG_STATE_HOME/susu,
// else ~/.local/state/susu.
func Path() string {
	dir := os.Getenv("SUSU_HOME")
	if dir == "" {
		if d := os.Getenv("XDG_STATE_HOME"); d != "" {
			dir = filepath.Join(d, "susu")
		} else if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".local", "state", "susu")
		}
	}
	return filepath.Join(dir, "approvals.json")
}

var (
	sendRe = regexp.MustCompile(`(?s)^\s*Send to (.+?) on [^:]+:\s*(.*?)\??\s*$`)
)

// Parse reads who and what a message question approves (a mail has its own
// form, ParseMail).
func Parse(q string) (to, text string, ok bool) {
	if m := sendRe.FindStringSubmatch(q); m != nil {
		return m[1], m[2], true
	}
	return "", "", false
}

// Normalize compares texts without their spacing, case or outer quotes.
func Normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Trim(s, `"' `))), " ")
}

func lock() (func(), error) {
	f, err := os.OpenFile(Path()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func load() []approval {
	var as []approval
	if data, err := os.ReadFile(Path()); err == nil {
		_ = json.Unmarshal(data, &as)
	}
	var fresh []approval
	for _, a := range as {
		if time.Since(a.At) < For && !a.Used {
			fresh = append(fresh, a)
		}
	}
	return fresh
}

func save(as []approval) error {
	data, err := json.Marshal(as)
	if err != nil {
		return err
	}
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, Path())
}

// Add keeps a yes Kousha gave to a send or action question (susu's broker
// calls it; other questions approve nothing).
func Add(question string) error {
	if !known(question) {
		return nil
	}
	unlock, err := lock()
	if err != nil {
		return err
	}
	defer unlock()
	return save(append(load(), approval{At: time.Now(), Text: question}))
}

func known(q string) bool {
	if _, _, ok := Parse(q); ok {
		return true
	}
	if _, ok := ParseMail(q); ok {
		return true
	}
	_, ok := ParseAction(q)
	return ok
}

// find looks for a fresh yes that fits; with use it is used up.
func find(fits func(question string) bool, use bool) bool {
	unlock, err := lock()
	if err != nil {
		return false
	}
	defer unlock()
	as := load()
	for i, a := range as {
		if fits(a.Text) {
			if use {
				as[i].Used = true
				_ = save(as)
			}
			return true
		}
	}
	return false
}

func fitsMessage(to, text string) func(string) bool {
	return func(q string) bool {
		ato, atext, ok := Parse(q)
		// a message goes to the one he said yes for
		return ok && Normalize(text) != "" && Normalize(atext) == Normalize(text) && Normalize(ato) == Normalize(to)
	}
}

// Has reports whether a fresh yes covers this message to a person, without
// using it up (a guard in front of the tool).
func Has(to, text string) bool { return find(fitsMessage(to, text), false) }

// Take uses up the fresh yes for this message; false when there is none.
func Take(to, text string) bool { return find(fitsMessage(to, text), true) }

// FromAgent reports whether a process, or one above it, is Claude Code or
// runs for it (SUSU_FROM, CLAUDECODE in its environment): its sends and
// changes need Kousha's yes.
func FromAgent(pid int) bool {
	for i := 0; i < 40 && pid > 1; i++ {
		if comm, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm"); err == nil && strings.TrimSpace(string(comm)) == "claude" {
			return true
		}
		if env, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ"); err == nil {
			for _, kv := range strings.Split(string(env), "\x00") {
				if strings.HasPrefix(kv, "SUSU_FROM=") || strings.HasPrefix(kv, "CLAUDECODE=") {
					return true
				}
			}
		}
		pid = parent(pid)
	}
	return false
}

func parent(pid int) int {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0
	}
	p, _ := strconv.Atoi(f[1])
	return p
}
