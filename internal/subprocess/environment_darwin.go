package subprocess

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// KERN_PROCARGS2 returns argc, the executable path with padding, argv,
// then the NUL-delimited environment. Skip argv even when it looks like env.
func processEnvironment(pid int) []byte {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil
	}
	count := binary.NativeEndian.Uint32(b)
	_, b, ok := bytes.Cut(b[4:], []byte{0})
	if !ok || count == 0 {
		return nil
	}
	b = bytes.TrimLeft(b, "\x00")
	for range count {
		_, b, ok = bytes.Cut(b, []byte{0})
		if !ok {
			return nil
		}
	}
	if end := bytes.Index(b, []byte{0, 0}); end >= 0 {
		b = b[:end]
	}
	return b
}
