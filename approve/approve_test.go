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
	f := Mail{Verb: MailForward, Ref: "1a2b3c4d", From: "Bob", Subject: "Re: Lunch (1pm)", To: []string{"carol@y.com"}, Cc: []string{"dan@y.com"}, Text: "FYI: see below"}
	q := f.Question()
	if !strings.HasPrefix(q, "Forward Bob's mail 'Re - Lunch [1pm]' (1a2b3c4d) to carol@y.com; cc dan@y.com: ") {
		t.Fatal(q)
	}
	Add(q)
	r := f
	r.Verb = MailReply
	if HasMail(r) {
		t.Fatal("a forward yes is not a reply yes")
	}
	r = f
	r.Ref = "ffff0000"
	if HasMail(r) {
		t.Fatal("another mail")
	}
	r = f
	r.Ref = "1a2b" // short form
	r.To = []string{"evil@y.com"}
	if HasMail(r) {
		t.Fatal("another recipient")
	}
	r.Loose = true
	if !HasMail(r) {
		t.Fatal("a guard that does not know the recipients yet")
	}
	if !TakeMail(f) {
		t.Fatal("the exact forward")
	}
}

func TestAction(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	a := Action{Kind: KindMailMove, Summary: "Move 2 mails (Lunch from Bob) to Archive", Keys: []string{"1a2b3c4d", "5e6f7a8b", "to=archive"}}
	if TakeAction(a) {
		t.Fatal("no yes, no change")
	}
	Add(a.Question())
	Add("Delete the cache?")
	b := a
	b.Keys = []string{"1a2b3c4d", "5e6f7a8b", "to=trash"}
	if HasAction(b) {
		t.Fatal("another target")
	}
	b.Keys = []string{"1a2b3c4d", "to=archive"}
	if HasAction(b) {
		t.Fatal("fewer mails is another change")
	}
	g := Action{Kind: KindMailMove, Loose: true, Keys: []string{"1a2b", "to=archive"}}
	if !HasAction(g) {
		t.Fatal("the guard looks")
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
