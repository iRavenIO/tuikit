package notify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSendToACommand(t *testing.T) {
	out := filepath.Join(t.TempDir(), "got")
	err := Send(context.Background(), "cat > "+out+"; echo \"$TUI_EVENT_TITLE\" >> "+out+".title",
		Event{Source: "mailtui", Kind: "mail", ID: "1", Title: "New mail from Sara"})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	var evs []Event
	if json.Unmarshal(data, &evs) != nil || len(evs) != 1 || evs[0].ID != "1" || evs[0].At.IsZero() {
		t.Fatalf("%s", data)
	}
	title, _ := os.ReadFile(out + ".title")
	if string(title) != "New mail from Sara\n" {
		t.Fatalf("%q", title)
	}
	if err := Send(context.Background(), "off", Event{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := Send(context.Background(), "susu", Event{ID: "x"}); err != ErrNoSusu {
		t.Fatalf("%v", err)
	}
}
