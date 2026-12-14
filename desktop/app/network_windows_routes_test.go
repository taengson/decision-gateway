package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestWindowsRouteParsingAndSelection(t *testing.T) {
	data := []byte(`IPv4 Routing Table
Active Routes:
   0.0.0.0          0.0.0.0       192.168.1.1    192.168.1.10   25
   192.168.1.0      255.255.255.0 On-link        192.168.1.10   281
   10.2.0.0         255.255.0.0   192.168.1.2    192.168.1.10   30
   10.2.0.0         255.255.0.0   192.168.1.3    192.168.1.10   40
Persistent Routes:
   10.3.0.0 255.255.0.0 192.168.1.5 1
`)
	routes, err := parseWindowsRoutes(data)
	if err != nil || len(routes) != 4 {
		t.Fatalf("routes: %+v, %v", routes, err)
	}
	r, ok := selectWindowsRoute(routes, netip.MustParseAddr("10.2.8.1"))
	if !ok || r.Prefix.String() != "10.2.0.0/16" || r.Gateway != "192.168.1.2" {
		t.Fatal(r, ok)
	}
	r, ok = selectWindowsRoute(routes, netip.MustParseAddr("192.168.1.4"))
	if !ok || r.Gateway != "" {
		t.Fatal(r, ok)
	}
	if got := exactWindowsRoutes(routes)["192.168.1.0/24"]; len(got) != 1 || got[0] != "<conflict>" {
		t.Fatal(got)
	}
	if got := exactWindowsRoutes(routes)["10.2.0.0/16"]; len(got) != 2 {
		t.Fatal(got)
	}
	if _, err := parseWindowsRoutes([]byte("invalid output")); err == nil {
		t.Fatal("invalid table accepted")
	}
}

func TestWindowsRouteApplyRejectsConflictAndInvalidValues(t *testing.T) {
	called := false
	command := func(context.Context, string, ...string) ([]byte, error) {
		called = true
		return nil, errors.New("must not run")
	}
	for _, status := range []RouteStatus{
		{Network: "192.168.20.0/24", Gateway: "192.168.1.1", State: "conflict"},
		{Network: "192.168.20.0/24", Gateway: "192.168.1.1;bad", State: "missing"},
		{Network: "0.0.0.0/0", Gateway: "192.168.1.1", State: "missing"},
	} {
		if err := addWindowsRoutes(context.Background(), command, []RouteStatus{status}, nil); err == nil {
			t.Fatalf("accepted %+v", status)
		}
	}
	if called {
		t.Fatal("command ran for unsafe route")
	}
}

func TestWindowsRouteApplyBuildsNonPersistentAdd(t *testing.T) {
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var local netip.Addr
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			if p, err := netip.ParsePrefix(address.String()); err == nil && p.Addr().Is4() {
				local = p.Addr()
				break
			}
		}
		if local.IsValid() {
			break
		}
	}
	if !local.IsValid() {
		t.Skip("no active IPv4 interface")
	}
	routes := []windowsRoute{{Local: local, Gateway: "192.168.1.1"}}
	var args []string
	command := func(_ context.Context, _ string, values ...string) ([]byte, error) { args = values; return nil, nil }
	status := RouteStatus{Network: "192.168.20.0/24", Gateway: "192.168.1.1", State: "missing"}
	if err := addWindowsRoutes(context.Background(), command, []RouteStatus{status}, routes); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, value := range []string{"-Verb RunAs", "'ADD'", "'192.168.20.0'", "'255.255.255.0'", "'192.168.1.1'", "'IF'"} {
		if !strings.Contains(joined, value) {
			t.Fatalf("missing %q in %q", value, joined)
		}
	}
	if strings.Contains(joined, "'-p'") {
		t.Fatal("route must not persist")
	}
}

func TestWindowsRouteSelectionRejectsAmbiguousMatch(t *testing.T) {
	routes, err := parseWindowsRoutes([]byte("0.0.0.0 0.0.0.0 192.168.1.1 192.168.1.10 25\n0.0.0.0 0.0.0.0 192.168.2.1 192.168.2.10 25\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := selectWindowsRoute(routes, netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("ambiguous route accepted")
	}
}
