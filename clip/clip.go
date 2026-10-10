// Package clip puts text on the clipboard: pbcopy on a Mac; wl-copy, xclip
// or xsel on Linux.
package clip

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Copy puts text on the clipboard.
func Copy(text string) error {
	var tries [][]string
	if runtime.GOOS == "darwin" {
		tries = [][]string{{"pbcopy"}}
	} else {
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			tries = append(tries, []string{"wl-copy"})
		}
		if os.Getenv("DISPLAY") != "" {
			tries = append(tries, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	for _, t := range tries {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		cmd := exec.Command(t[0], t[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return errors.New("no clipboard here (wl-copy, xclip or xsel is needed on Linux)")
}
