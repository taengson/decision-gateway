//go:build windows

package main

import (
	"errors"
	"os"
	"syscall"
)

// Windows reports bind failures with WSA errno values (10048/10049) that do not
// match the POSIX constants, so classify them explicitly.
func isAddressInUse(err error) bool {
	var se *os.SyscallError
	if !errors.As(err, &se) {
		return false
	}
	if errno, ok := se.Err.(syscall.Errno); ok {
		return errno == 10048
	}
	return false
}

func isAddressUnavailable(err error) bool {
	var se *os.SyscallError
	if !errors.As(err, &se) {
		return false
	}
	if errno, ok := se.Err.(syscall.Errno); ok {
		return errno == 10049
	}
	return false
}
