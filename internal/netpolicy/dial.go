package netpolicy

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

func TargetDialer() *net.Dialer {
	return &net.Dialer{Timeout: 3 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		// ControlContext receives the resolved numeric address that will actually
		// be dialled. Never validate one DNS lookup and dial a second unchecked one.
		host, _, err := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return errors.New("disallowed target address")
		}
		return nil
	}}
}
