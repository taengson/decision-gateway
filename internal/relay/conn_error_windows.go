//go:build windows

package relay

import (
	"errors"
	"os"
	"syscall"
)

// Windows reports refused connections with WSAEADDRINUSE-class errno values
// that do not match the POSIX constant, so classify them explicitly.
func isConnectionRefused(err error) bool {
	var se *os.SyscallError
	if !errors.As(err, &se) {
		return false
	}
	if errno, ok := se.Err.(syscall.Errno); ok {
		return errno == 10061
	}
	return false
}
