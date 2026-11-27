package relay

import (
	"decision-gateway/internal/netpolicy"
	"net"
)

func targetDialer() *net.Dialer { return netpolicy.TargetDialer() }
