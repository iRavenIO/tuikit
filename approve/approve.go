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
	"os/user"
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
// else ~/.local/state/susu. For a tool run for an agent no environment
// decides it (an agent could point it at a yes it wrote itself): it is the
// user's own home from the password database.
func Path() string {
	if CallerIsAgent(os.Getpid()) {
		if u, err := user.Current(); err == nil && u.HomeDir != "" {
			return filepath.Join(u.HomeDir, ".local", "state", "susu", "approvals.json")
		}
	}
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
	sendRe = regexp.MustCompile(`(?s)^\s*Send to (.+?) on ([^:]+):\s*(.*?)\??\s*$`)
)

// Parse reads who and what a message question approves (a mail has its own
// form, ParseMail).
func Parse(q string) (to, text string, ok bool) {
	to, _, text, ok = ParseOn(q)
	return to, text, ok
}

// ParseOn is Parse with the service the message was approved on.
func ParseOn(q string) (to, service, text string, ok bool) {
	if m := sendRe.FindStringSubmatch(q); m != nil {
		return m[1], strings.TrimSpace(m[2]), m[3], true
	}
	return "", "", "", false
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
	if SelfIsAgent() {
		return false // the agent user never holds Kousha's yes: the tool must run as him
	}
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
				if save(as) != nil {
					return false // not marked used: it could be used again, so it is not used at all
				}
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
// It does not look at the service: a tool that knows it uses TakeOn.
func Take(to, text string) bool { return find(fitsMessage(to, text), true) }

func fitsMessageOn(to, service, text string) func(string) bool {
	return func(q string) bool {
		ato, aservice, atext, ok := ParseOn(q)
		// a yes for WhatsApp is not a yes for Telegram
		return ok && Normalize(service) != "" && Normalize(aservice) == Normalize(service) &&
			Normalize(text) != "" && Normalize(atext) == Normalize(text) && Normalize(ato) == Normalize(to)
	}
}

// HasOn reports whether a fresh yes covers this message to a person on
// this service, without using it up.
func HasOn(to, service, text string) bool { return find(fitsMessageOn(to, service, text), false) }

// TakeOn uses up the fresh yes for this message to a person on this
// service; false when there is none (a yes on another service is none).
func TakeOn(to, service, text string) bool { return find(fitsMessageOn(to, service, text), true) }

// AgentUser is the Unix user susu's Main and agents run as. A process of
// that user is an agent by the kernel: a uid cannot be shed.
const AgentUser = "susu-agent"

// IsAgentUID reports whether uid is the agent user's (false when there is
// no such user, or it is the caller's own: Kousha is never his agent).
func IsAgentUID(uid int) bool {
	u, err := user.Lookup(AgentUser)
	if err != nil || uid < 0 {
		return false
	}
	n, err := strconv.Atoi(u.Uid)
	return err == nil && n > 0 && n == uid
}

// SelfIsAgent reports whether this process runs as the agent user.
func SelfIsAgent() bool { return SelfAgent() }

// CallerIsAgent and SelfAgent are FromAgent and the uid check. Tests (which
// Claude Code itself runs, so they would count as an agent) replace them in
// their TestMain, so a test never reaches Kousha's real approvals file.
var (
	CallerIsAgent = FromAgent
	SelfAgent     = func() bool { return IsAgentUID(os.Getuid()) }
)

// FromAgent reports whether a process is the agent user's, or it or one
// above it is Claude Code or runs for it (SUSU_FROM, CLAUDECODE in its
// environment): its sends and changes need Kousha's yes.
func FromAgent(pid int) bool { return fromAgent(pid, systemProcs) }

// procs is how the walk reads a process. Each read says whether it
// worked: a process of another user, or a hardened one, may refuse.
type procs struct {
	uid    func(pid int) int              // the user id, -1 when unknown
	name   func(pid int) (string, bool)   // the command name
	env    func(pid int) ([]string, bool) // KEY=VALUE entries
	parent func(pid int) int              // 0 when unknown
}

// systemProcs reads the running system (procs_linux.go, procs_darwin.go).
var systemProcs = procs{uid: procUID, name: procName, env: procEnv, parent: procParent}

// maxSteps is how far up the walk goes.
const maxSteps = 40

// fromAgent walks from pid up. A step whose environment cannot be read is
// unknown, not an agent: the walk goes on up. Counting it as an agent
// would make every process under a root-owned parent (login, sshd) an
// agent, and the owner's own shell with it.
func fromAgent(pid int, p procs) bool {
	if IsAgentUID(p.uid(pid)) {
		return true // the agent user's: whatever ran it, whatever env it dropped
	}
	for i := 0; i < maxSteps && pid > 1; i++ {
		if name, ok := p.name(pid); ok && name == "claude" {
			return true
		}
		if env, ok := p.env(pid); ok && hasAgentMark(env) {
			return true
		}
		pid = p.parent(pid)
	}
	return false
}

func hasAgentMark(env []string) bool {
	for _, kv := range env {
		if strings.HasPrefix(kv, "SUSU_FROM=") || strings.HasPrefix(kv, "CLAUDECODE=") {
			return true
		}
	}
	return false
}
