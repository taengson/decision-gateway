package desktop

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32Lock = syscall.NewLazyDLL("kernel32.dll")
	lockFileEx   = kernel32Lock.NewProc("LockFileEx")
	unlockFileEx = kernel32Lock.NewProc("UnlockFileEx")
)

func lockInstance(f *os.File) error {
	var overlapped syscall.Overlapped
	r, _, err := lockFileEx.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if r == 0 {
		return err
	}
	return nil
}

func unlockInstance(f *os.File) error {
	var overlapped syscall.Overlapped
	r, _, err := unlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if r == 0 {
		return err
	}
	return nil
}
