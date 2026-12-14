//go:build !windows

package desktop

import (
	"os"
	"syscall"
)

func lockInstance(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func unlockInstance(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
