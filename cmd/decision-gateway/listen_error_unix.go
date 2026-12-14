//go:build !windows

package main

import (
	"errors"
	"syscall"
)

func isAddressInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

func isAddressUnavailable(err error) bool {
	return errors.Is(err, syscall.EADDRNOTAVAIL)
}
