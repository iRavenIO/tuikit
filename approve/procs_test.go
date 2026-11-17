package approve

import (
	"encoding/binary"
	"reflect"
	"testing"
)

func procargs(order binary.ByteOrder, argc int, exe string, rest ...string) []byte {
	b := make([]byte, 4)
	order.PutUint32(b, uint32(argc))
	b = append(b, exe...)
	b = append(b, 0, 0, 0) // the path's end and its padding
	for _, s := range rest {
		b = append(b, s...)
		b = append(b, 0)
	}
	return b
}

func TestParseProcArgs2(t *testing.T) {
	le, be := binary.LittleEndian, binary.BigEndian
	for _, tc := range []struct {
		name      string
		order     binary.ByteOrder
		buf       []byte
		args, env []string
		ok        bool
	}{
		{"little endian", le, procargs(le, 2, "/bin/sh", "sh", "-c", "A=1", "CLAUDECODE=1"),
			[]string{"sh", "-c"}, []string{"A=1", "CLAUDECODE=1"}, true},
		{"big endian", be, procargs(be, 1, "/bin/x", "x", "K=v"), []string{"x"}, []string{"K=v"}, true},
		{"no environment", le, procargs(le, 1, "/bin/x", "x"), []string{"x"}, nil, true},
		{"empty value kept", le, procargs(le, 1, "/bin/x", "x", "E="), []string{"x"}, []string{"E="}, true},
		{"trailing padding", le, append(procargs(le, 1, "/bin/x", "x", "K=v"), 0, 0, 0), []string{"x"}, []string{"K=v"}, true},
		{"too short", le, []byte{1, 0}, nil, nil, false},
		{"negative count", le, procargs(le, -1, "/bin/x"), nil, nil, false},
		{"fewer arguments than the count", le, procargs(le, 3, "/bin/x", "x"), nil, nil, false},
		{"empty", le, nil, nil, nil, false},
	} {
		args, env, ok := parseProcArgs2Order(tc.buf, tc.order)
		if ok != tc.ok || !reflect.DeepEqual(args, tc.args) || !reflect.DeepEqual(env, tc.env) {
			t.Errorf("%s: %q %q %v", tc.name, args, env, ok)
		}
	}
}

// fakeProc is one process of a fake table.
type fakeProc struct {
	uid, parent int
	name        string
	env         []string
	envOK       bool
}

func fakeProcs(table map[int]fakeProc) procs {
	return procs{
		uid: func(pid int) int {
			if p, ok := table[pid]; ok {
				return p.uid
			}
			return -1
		},
		name:   func(pid int) (string, bool) { p, ok := table[pid]; return p.name, ok },
		env:    func(pid int) ([]string, bool) { p, ok := table[pid]; return p.env, ok && p.envOK },
		parent: func(pid int) int { return table[pid].parent },
	}
}

func TestFromAgentWalk(t *testing.T) {
	const me = 1000
	chain := func(mod func(map[int]fakeProc)) map[int]fakeProc {
		tb := map[int]fakeProc{
			10: {uid: me, parent: 9, name: "msgtui", env: []string{"HOME=/h"}, envOK: true},
			9:  {uid: me, parent: 8, name: "zsh", env: []string{"HOME=/h"}, envOK: true},
			8:  {uid: me, parent: 7, name: "term", env: []string{"HOME=/h"}, envOK: true},
			7:  {uid: 0, parent: 1, name: "login", envOK: false},
		}
		if mod != nil {
			mod(tb)
		}
		return tb
	}
	long := map[int]fakeProc{}
	for i := 2; i <= 100; i++ {
		long[i] = fakeProc{uid: me, parent: i - 1, name: "x", envOK: true}
	}
	long[2] = fakeProc{uid: me, parent: 1, name: "claude", envOK: true} // 98 steps up from 100
	near := map[int]fakeProc{}
	for i := 2; i <= 50; i++ {
		near[i] = fakeProc{uid: me, parent: i - 1, name: "x", envOK: true}
	}
	near[11] = fakeProc{uid: me, parent: 10, name: "claude", envOK: true} // 39 steps up from 50

	for _, tc := range []struct {
		name  string
		table map[int]fakeProc
		pid   int
		want  bool
	}{
		{"a plain chain", chain(nil), 10, false},
		{"claude above", chain(func(t map[int]fakeProc) { f := t[8]; f.name = "claude"; t[8] = f }), 10, true},
		{"CLAUDECODE above", chain(func(t map[int]fakeProc) { f := t[9]; f.env = []string{"CLAUDECODE=1"}; t[9] = f }), 10, true},
		{"SUSU_FROM on itself", chain(func(t map[int]fakeProc) { f := t[10]; f.env = []string{"SUSU_FROM=susu"}; t[10] = f }), 10, true},
		{"a mark in a name is not a mark", chain(func(t map[int]fakeProc) { f := t[9]; f.env = []string{"XCLAUDECODE=1", "A=CLAUDECODE=1"}; t[9] = f }), 10, false},
		{"unreadable environment goes on up", chain(func(t map[int]fakeProc) {
			f := t[9]
			f.envOK = false
			t[9] = f
			g := t[8]
			g.env = []string{"CLAUDECODE=1"}
			t[8] = g
		}), 10, true},
		{"unreadable alone is not an agent", chain(func(t map[int]fakeProc) { f := t[9]; f.envOK = false; t[9] = f }), 10, false},
		{"unknown pid", chain(nil), 99, false},
		{"init", chain(nil), 1, false},
		{"a loop ends", map[int]fakeProc{5: {uid: me, parent: 6, envOK: true}, 6: {uid: me, parent: 5, envOK: true}}, 5, false},
		{"claude within 40 steps", near, 50, true},
		{"claude beyond 40 steps", long, 100, false},
	} {
		if got := fromAgent(tc.pid, fakeProcs(tc.table)); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
