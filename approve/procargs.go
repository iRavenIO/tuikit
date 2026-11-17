package approve

import "encoding/binary"

// parseProcArgs2 reads what macOS's kern.procargs2 returns for a process:
// an int32 argument count (host byte order), the executable's path and a
// run of NULs, then argc arguments and the environment, each ended by a
// NUL. ok is false when the buffer is not that shape. It has no build tag
// so its tests run everywhere.
func parseProcArgs2(buf []byte) (args, env []string, ok bool) {
	return parseProcArgs2Order(buf, nativeOrder())
}

func parseProcArgs2Order(buf []byte, order binary.ByteOrder) (args, env []string, ok bool) {
	if len(buf) < 4 {
		return nil, nil, false
	}
	argc := int(int32(order.Uint32(buf)))
	if argc < 0 {
		return nil, nil, false
	}
	i := 4
	// the executable path, then the padding NULs
	for i < len(buf) && buf[i] != 0 {
		i++
	}
	for i < len(buf) && buf[i] == 0 {
		i++
	}
	next := func() (string, bool) {
		if i >= len(buf) {
			return "", false
		}
		j := i
		for j < len(buf) && buf[j] != 0 {
			j++
		}
		s := string(buf[i:j])
		i = j + 1
		return s, true
	}
	for n := 0; n < argc; n++ {
		s, more := next()
		if !more {
			return nil, nil, false
		}
		args = append(args, s)
	}
	for {
		s, more := next()
		if !more || s == "" {
			break // the end, or the NULs the kernel pads the strings with
		}
		env = append(env, s)
	}
	return args, env, true
}
