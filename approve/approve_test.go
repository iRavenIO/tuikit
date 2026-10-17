package approve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTake(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	if Take("Sara", "see you at one") {
		t.Fatal("no yes, no send")
	}
	Add("Send to Sara on WhatsApp: see you at one?")
	Add("Delete the cache?")
	if Take("Bob", "see you at one") || Take("Sara", "see you") {
		t.Fatal("another recipient or another text is not approved")
	}
	if !Has("sara", "See you at one") || !Take("sara", "See you at one") {
		t.Fatal("the yes covers that send")
	}
	if Take("Sara", "see you at one") {
		t.Fatal("one yes, one send")
	}
	Add("Send by mail to bob@x.org: Thanks!")
	if Take("bob@x.org", "Thanks!") {
		t.Fatal("a mail yes is not a message yes")
	}
}

func TestFromAgent(t *testing.T) {
	if FromAgent(1) {
		t.Error("init is no agent")
	}
	_ = os.Getpid()
}

func TestMail(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	dir := t.TempDir()
	pdf := filepath.Join(dir, "report.pdf")
	os.WriteFile(pdf, []byte("one"), 0o600)
	m := Mail{Verb: MailSend, To: []string{"Alice <Alice@X.com>"}, Files: []string{FileLabel(pdf)}, Text: "Here it is"}
	if TakeMail(m) {
		t.Fatal("no yes, no mail")
	}
	q := m.Question()
	if !strings.HasPrefix(q, "Send by mail to alice@x.com, with report.pdf (") {
		t.Fatalf("the question names them: %s", q)
	}
	Add(q)
	other := m
	other.To = []string{"mallory@x.com"}
	if HasMail(other) {
		t.Fatal("another recipient")
	}
	other = m
	other.Bcc = []string{"mallory@x.com"}
	if HasMail(other) {
		t.Fatal("a hidden copy")
	}
	other = m
	os.WriteFile(pdf, []byte("two"), 0o600)
	other.Files = []string{FileLabel(pdf)}
	if HasMail(other) {
		t.Fatal("a swapped file")
	}
	other.Files = nil
	if HasMail(other) {
		t.Fatal("a dropped file is another mail")
	}
	if !HasMail(Mail{Verb: MailSend, To: []string{"alice@x.com"}, Files: m.Files, Text: "here it is", Loose: false}) || !TakeMail(m) || TakeMail(m) {
		t.Fatal("the exact mail goes once")
	}
}

func TestMailPass(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	f := Mail{Verb: MailForward, Ref: "1a2b3c4d5e", From: "Bob", Subject: "Re: Lunch (1pm)", To: []string{"carol@y.com"}, Cc: []string{"dan@y.com"}, Text: "FYI: see below"}
	q := f.Question()
	if !strings.HasPrefix(q, "Forward Bob's mail 'Re - Lunch [1pm]' (1a2b3c4d5e) to carol@y.com; cc dan@y.com: ") {
		t.Fatal(q)
	}
	Add(q)
	r := f
	r.Verb = MailReply
	if HasMail(r) {
		t.Fatal("a forward yes is not a reply yes")
	}
	r = f
	r.Ref = "ffff000011"
	if HasMail(r) {
		t.Fatal("another mail")
	}
	r = f
	r.To = []string{"evil@y.com"}
	if HasMail(r) {
		t.Fatal("another recipient")
	}
	r.Loose = true
	if !HasMail(r) {
		t.Fatal("a guard that does not know the recipients yet")
	}
	r.Ref = "1a2b" // the start of an ID could name another mail
	if HasMail(r) {
		t.Fatal("a short form names no mail")
	}
	r = f
	r.Subject = "Salaries 2026"
	if HasMail(r) {
		t.Fatal("another mail's subject")
	}
	if !TakeMail(f) {
		t.Fatal("the exact forward")
	}
}

func TestAction(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	a := Action{Kind: KindMailMove, Summary: "Move 2 mails (Lunch from Bob) to Archive", Keys: []string{"1a2b3c4d5e", "5e6f7a8b9c", "to=archive"}}
	if TakeAction(a) {
		t.Fatal("no yes, no change")
	}
	Add(a.Question())
	Add("Delete the cache?")
	b := a
	b.Keys = []string{"1a2b3c4d5e", "5e6f7a8b9c", "to=trash"}
	if HasAction(b) {
		t.Fatal("another target")
	}
	b.Keys = []string{"1a2b3c4d5e", "to=archive"}
	if HasAction(b) {
		t.Fatal("fewer mails is another change")
	}
	g := Action{Kind: KindMailMove, Loose: true, Keys: []string{"1a2b3c4d5e", "to=archive"}}
	if !HasAction(g) {
		t.Fatal("the guard looks")
	}
	if HasAction(Action{Kind: KindMailMove, Loose: true, Keys: []string{"1a2b", "to=archive"}}) {
		t.Fatal("the start of an ID names no mail")
	}
	g.Kind = KindMailDelete
	if HasAction(g) {
		t.Fatal("another kind")
	}
	if !TakeAction(a) || TakeAction(a) {
		t.Fatal("once")
	}
	c := Action{Kind: KindCalAdd, Summary: "Add to calendar: Lunch on Mon 1 Jan 13:00", Keys: []string{"event=" + Digest("x")}}
	Add(c.Question())
	if !TakeAction(c) {
		t.Fatal(c.Question())
	}
	// a contact's delete is not a mail's
	d := Action{Kind: KindConDelete, Summary: "Delete contact 'Ali Ahmadi'", Keys: []string{"contact=ab12cd34"}}
	if b, ok := ParseAction(d.Question()); !ok || b.Kind != KindConDelete {
		t.Fatalf("%q read as %+v", d.Question(), b)
	}
	for q, kind := range map[string]string{"Add contact 'Ali' to iCloud [contact=x]?": KindConAdd,
		"Change contact 'Ali' [contact=x to=y]?": KindConEdit, "Delete 2 mails [a b]?": KindMailDelete} {
		if b, ok := ParseAction(q); !ok || b.Kind != kind {
			t.Errorf("%q read as %+v", q, b)
		}
	}
	Add(d.Question())
	if TakeAction(Action{Kind: KindMailDelete, Keys: []string{"contact=ab12cd34"}}) || !TakeAction(d) {
		t.Fatal("a contact yes is for that contact change only")
	}
}

// A tool run for an agent reads Kousha's yes only from his own home: an
// environment that points elsewhere (a forged approvals file) is ignored.
func TestPathIgnoresTheEnvironmentForAnAgent(t *testing.T) {
	forged := t.TempDir()
	t.Setenv("SUSU_HOME", forged)
	CallerIsAgent = func(int) bool { return true } // this tool runs for an agent
	defer func() { CallerIsAgent = func(int) bool { return false } }()
	if p := Path(); strings.HasPrefix(p, forged) {
		t.Fatalf("an agent's tool must not take the yes from %s", p)
	}
}

// The agent user never holds a yes: its tool must run as Kousha.
func TestTheAgentUserHoldsNoYes(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	if err := Add("Send to Sara on WhatsApp: hi?"); err != nil {
		t.Fatal(err)
	}
	SelfAgent = func() bool { return true }
	defer func() { SelfAgent = func() bool { return false } }()
	if Has("Sara", "hi") || Take("Sara", "hi") {
		t.Fatal("a yes was used by the agent user")
	}
}

// Claude Code runs these tests: as an agent, Path would leave SUSU_HOME for
// the real home. The tests always run as Kousha unless one says otherwise.
func TestMain(m *testing.M) {
	CallerIsAgent = func(int) bool { return false }
	SelfAgent = func() bool { return false }
	os.Exit(m.Run())
}

// A yes holds on the service it was given for, and one that cannot be
// marked used is not used.
func TestTakeOnBindsTheService(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	Add("Send to Sara on WhatsApp: see you at one?")
	if TakeOn("Sara", "Telegram", "see you at one") || HasOn("Sara", "", "see you at one") {
		t.Fatal("a yes for WhatsApp is not a yes for Telegram, nor for no service")
	}
	if !TakeOn("sara", "whatsapp", "See you at one") || TakeOn("Sara", "WhatsApp", "see you at one") {
		t.Fatal("once, on its own service")
	}
	Add("Send to Bob on Signal: ok?")
	os.Chmod(filepath.Dir(Path()), 0o500) // it cannot be written: not marked used
	defer os.Chmod(filepath.Dir(Path()), 0o700)
	if TakeOn("Bob", "Signal", "ok") {
		t.Fatal("a yes that could not be marked used was used")
	}
}
