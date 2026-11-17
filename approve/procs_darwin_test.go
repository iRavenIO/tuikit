//go:build darwin

package approve

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The test process runs a child with and without CLAUDECODE; the child's
// own pid is asked about. Skipped when the environment cannot be read.
func TestFromAgentDarwinChild(t *testing.T) {
	run := func(env []string) (int, func()) {
		// the test binary itself: the kernel hides the environment of
		// Apple's own binaries (/bin/sleep), and shows it for ours
		cmd := exec.Command(os.Args[0], "-test.run=^TestSleepHelper$")
		cmd.Env = append(env, "APPROVE_SLEEP_HELPER=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd.Process.Pid, func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	}
	var base []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDECODE=") && !strings.HasPrefix(kv, "SUSU_FROM=") {
			base = append(base, kv)
		}
	}
	pid, stop := run(append(append([]string{}, base...), "CLAUDECODE=1"))
	defer stop()
	if _, ok := procEnv(pid); !ok {
		t.Skip("the child's environment cannot be read here")
	}
	if !hasAgentMark(mustEnv(t, pid)) || !FromAgent(pid) {
		t.Error("a child with CLAUDECODE=1 is not seen as an agent")
	}
	clean, stop2 := run(base)
	defer stop2()
	if env, ok := procEnv(clean); !ok || hasAgentMark(env) {
		t.Skip("the clean child cannot be read, or is marked by something else")
	}
	// The walk goes on up into this test process. When Claude Code runs
	// the test, something above is an agent and the clean child is too;
	// otherwise it must not be.
	if got, want := FromAgent(clean), FromAgent(os.Getpid()); got != want {
		t.Errorf("a child without the mark: %v, its parent: %v", got, want)
	}
}

// TestSleepHelper is the child the test above starts; alone it does nothing.
func TestSleepHelper(t *testing.T) {
	if os.Getenv("APPROVE_SLEEP_HELPER") == "1" {
		time.Sleep(time.Minute)
	}
}

func mustEnv(t *testing.T, pid int) []string {
	env, ok := procEnv(pid)
	if !ok {
		t.Skip("environment unreadable")
	}
	return env
}
