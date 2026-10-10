// Package notify tells someone about new things a tool has seen: new mail,
// a message, a calendar event, a reminder. Where it goes is the tool's
// "notify" setting:
//
//	off      nothing (the default)
//	susu     susu, the personal assistant (susu notify --json)
//	COMMAND  any command: the event as JSON on its standard input, and in
//	         TUI_EVENT_TITLE, TUI_EVENT_KIND, TUI_EVENT_SOURCE, TUI_EVENT_ID
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Event is one new thing.
type Event struct {
	Source   string    `json:"source"`           // the tool: mailtui, caltui, watui
	Kind     string    `json:"kind"`             // mail, message, event, reminder
	ID       string    `json:"id"`               // unique within the tool, so it is told once
	Title    string    `json:"title"`            // a sentence to say for it alone
	Short    string    `json:"short,omitempty"`  // a few words for a list: "from Sara about lunch"
	Detail   string    `json:"detail,omitempty"` // more, for a summary
	Account  string    `json:"account,omitempty"`
	Sender   string    `json:"sender,omitempty"`   // who it is from: an address, a name
	Known    bool      `json:"known,omitempty"`    // someone in the contacts, or written to before
	Personal bool      `json:"personal,omitempty"` // written to the person (not a list, not a group)
	At       time.Time `json:"at"`
	Expires  time.Time `json:"expires,omitempty"` // not worth telling after this
	Urgent   bool      `json:"urgent,omitempty"`  // tell at once (a reminder)
}

// ErrNoSusu: the setting is susu, and susu is not installed.
var ErrNoSusu = errors.New("notify = susu, but susu is not installed")

// Valid says whether a setting can be used ("" and "off" are).
func Valid(setting string) error {
	switch strings.TrimSpace(setting) {
	case "", "off", "susu":
		return nil
	}
	if _, err := exec.LookPath(strings.Fields(setting)[0]); err != nil {
		return fmt.Errorf("notify: %v", err)
	}
	return nil
}

// On says whether the setting sends anywhere.
func On(setting string) bool {
	s := strings.TrimSpace(setting)
	return s != "" && s != "off"
}

// Send hands events over (nothing when the setting is off).
func Send(ctx context.Context, setting string, events ...Event) error {
	if !On(setting) || len(events) == 0 {
		return nil
	}
	now := time.Now()
	for i := range events {
		if events[i].At.IsZero() {
			events[i].At = now
		}
	}
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if strings.TrimSpace(setting) == "susu" {
		path, err := exec.LookPath("susu")
		if err != nil {
			return ErrNoSusu
		}
		cmd = exec.CommandContext(ctx, path, "notify", "--json")
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", setting)
		e := events[0]
		cmd.Env = append(os.Environ(), "TUI_EVENT_TITLE="+e.Title, "TUI_EVENT_KIND="+e.Kind,
			"TUI_EVENT_SOURCE="+e.Source, "TUI_EVENT_ID="+e.ID, fmt.Sprintf("TUI_EVENT_COUNT=%d", len(events)))
	}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("notify: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
