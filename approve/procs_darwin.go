//go:build darwin

package approve

import (
	"bytes"

	"golang.org/x/sys/unix"
)

// macOS has no /proc: the same facts come from sysctl. kern.proc.pid gives
// the process record (name, user, parent); kern.procargs2 gives its
// arguments and environment, which the kernel shows to the same user.

func kinfo(pid int) *unix.KinfoProc {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k == nil || int(k.Proc.P_pid) != pid {
		return nil
	}
	return k
}

func procUID(pid int) int {
	k := kinfo(pid)
	if k == nil {
		return -1
	}
	return int(k.Eproc.Ucred.Uid)
}

func procName(pid int) (string, bool) {
	k := kinfo(pid)
	if k == nil {
		return "", false
	}
	return string(bytes.TrimRight(k.Proc.P_comm[:], "\x00")), true
}

func procParent(pid int) int {
	k := kinfo(pid)
	if k == nil {
		return 0
	}
	return int(k.Eproc.Ppid)
}

func procEnv(pid int) ([]string, bool) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, false
	}
	_, env, ok := parseProcArgs2(buf)
	return env, ok
}
