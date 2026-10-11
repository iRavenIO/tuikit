package approve

import (
	"os"
	"testing"
)

func TestTake(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	if Take("Sara", "see you at one", false) {
		t.Fatal("no yes, no send")
	}
	Add("Send to Sara on WhatsApp: see you at one?")
	Add("Delete the cache?")
	if Take("Bob", "see you at one", false) || Take("Sara", "see you", false) {
		t.Fatal("another recipient or another text is not approved")
	}
	if !Has("sara", "See you at one", false) || !Take("sara", "See you at one", false) {
		t.Fatal("the yes covers that send")
	}
	if Take("Sara", "see you at one", false) {
		t.Fatal("one yes, one send")
	}
	Add("Send by mail to Bob: Thanks!")
	if !Take("", "Thanks!", true) {
		t.Fatal("a mail yes")
	}
}

func TestFromAgent(t *testing.T) {
	if FromAgent(1) {
		t.Error("init is no agent")
	}
	_ = os.Getpid()
}
