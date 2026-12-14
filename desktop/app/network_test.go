package main

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDescribeInterfaceReportsFlagsAndIPv4Only(t *testing.T) {
	iface := net.Interface{Name: "en1", Flags: net.FlagUp}
	addresses := []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.50.8"), Mask: net.CIDRMask(24, 32)}, &net.IPNet{IP: net.ParseIP("2001:db8::1"), Mask: net.CIDRMask(64, 128)}}
	got := describeInterface(iface, addresses, nil)
	if got.Name != "en1" || !got.Up || got.Loopback || got.AddressError || !reflect.DeepEqual(got.IPv4, []string{"192.168.50.8/24"}) {
		t.Fatal(got)
	}
	got = describeInterface(net.Interface{Name: "test"}, nil, errors.New("unavailable"))
	if got.Up || !got.AddressError || len(got.IPv4) != 0 {
		t.Fatal(got)
	}
}

func TestParseDefaultRoutesKeepsScopedRoutesDistinct(t *testing.T) {
	data := "Destination Gateway Flags Netif\ndefault 172.16.100.1 UGScg en0\ndefault 192.168.50.1 UGScIg en1\n192.168.20 192.168.50.1 UGSc en1\n"
	want := []DefaultRoute{{Interface: "en0", Gateway: "172.16.100.1"}, {Interface: "en1", Gateway: "192.168.50.1", Scoped: true}}
	if got := parseDefaultRoutes("darwin", data); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	data = "default via 192.168.1.1 dev eth0 proto dhcp\ndefault dev eth1 scope link\n"
	want = []DefaultRoute{{Interface: "eth0", Gateway: "192.168.1.1"}, {Interface: "eth1"}}
	if got := parseDefaultRoutes("linux", data); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseNetworkGateways(t *testing.T) {
	tests := []struct {
		os   string
		data string
		want []GatewayOption
	}{
		{"darwin", "Destination Gateway Flags Netif\ndefault 192.168.50.1 UGSc en0\n192.168.20 192.168.50.1 UGSc en0\ndefault 172.16.0.1 UGScIg en1\n192.168.50 link#8 UCS en0\n", []GatewayOption{{Gateway: "172.16.0.1", Interface: "en1"}, {Gateway: "192.168.50.1", Interface: "en0"}}},
		{"linux", `[{"dst":"default","gateway":"192.168.50.1","dev":"eth0"},{"dst":"192.168.20.0/24","gateway":"192.168.50.1","dev":"eth0"},{"dst":"default","gateway":"172.16.0.1","dev":"eth1"},{"dst":"10.0.0.0/8","gateway":"10.1.1.1","dev":"eth2","flags":["linkdown"]},{"dst":"10.2.0.0/16","dev":"eth3"}]`, []GatewayOption{{Gateway: "172.16.0.1", Interface: "eth1"}, {Gateway: "192.168.50.1", Interface: "eth0"}}},
	}
	for _, tc := range tests {
		got, err := parseNetworkGateways(tc.os, []byte(tc.data))
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: got %#v err %v", tc.os, got, err)
		}
	}
	if _, err := parseNetworkGateways("linux", []byte("null")); err == nil {
		t.Fatal("accepted missing route table")
	}
}

func TestNormalizeRoutes(t *testing.T) {
	got, err := normalizeRoutes([]RoutePlan{{"192.168.20.10/24", "192.168.50.1"}})
	if err != nil || !reflect.DeepEqual(got, []RoutePlan{{"192.168.20.0/24", "192.168.50.1"}}) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	for _, r := range [][]RoutePlan{
		{{"0.0.0.0/0", "192.168.50.1"}}, {{"192.168.20.0/24; rm -rf /", "192.168.50.1"}}, {{"192.168.20.0/24", "192.168.50.1; whoami"}}, {{"192.168.20.0/24", "192.168.50.1"}, {"192.168.20.9/24", "192.168.50.2"}},
	} {
		if _, err := normalizeRoutes(r); err == nil {
			t.Fatalf("accepted invalid route: %v", r)
		}
	}
}

func TestRouteComparisonUsesExactEntry(t *testing.T) {
	command := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "/usr/sbin/netstat" {
			return []byte("Destination Gateway Flags Netif\ndefault 192.168.50.1 UGSc en1\n192.168.20 192.168.50.1 UGSc en1\n192.168.30 192.168.50.2 UGSc en1\n192.168.40.7 192.168.50.1 UHLW en1\n"), nil
		}
		if name == "/sbin/route" {
			return []byte("destination: 192.168.20.0\ngateway: 192.168.50.1\ninterface: en1\n"), nil
		}
		return nil, errors.New("unexpected command")
	}
	plans := []RoutePlan{{"192.168.20.0/24", "192.168.50.1"}, {"192.168.30.0/24", "192.168.50.1"}, {"192.168.40.0/24", "192.168.50.1"}}
	got, err := routeStatuses("darwin", command, plans)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"applied", "conflict", "missing"} {
		if got[i].State != want || got[i].Interface != "en1" {
			t.Fatalf("route %d: %+v", i, got[i])
		}
	}
}

func TestRouteLookupAndMissingFile(t *testing.T) {
	command := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "ip" {
			return []byte("192.168.20.10 via 192.168.50.1 dev eth1 src 192.168.50.8\n"), nil
		}
		return nil, errors.New("unexpected")
	}
	r := routeLookup("linux", command, "192.168.20.10")
	if r.State != "selected" || r.Interface != "eth1" || r.SelectedGateway != "192.168.50.1" {
		t.Fatal(r)
	}
	if r = routeLookup("linux", command, "192.168.20.10;bad"); r.State != "unknown" {
		t.Fatal(r)
	}
	p, err := loadRoutePlans(filepath.Join(t.TempDir(), "missing"))
	if err != nil || len(p) != 0 {
		t.Fatal(p, err)
	}
	if _, err = routeStatuses("unsupported", command, nil); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatal(err)
	}
}

func TestRouteCommandsNeverOverwriteAndRejectUnsafeArguments(t *testing.T) {
	statuses := []RouteStatus{{Network: "192.168.20.0/24", Gateway: "192.168.50.1", State: "applied"}, {Network: "192.168.30.0/24", Gateway: "192.168.50.1", State: "missing"}}
	commands, err := routeCommands(statuses)
	if err != nil || !reflect.DeepEqual(commands, []string{"/sbin/route -n add -net 192.168.30.0/24 192.168.50.1"}) {
		t.Fatal(commands, err)
	}
	for _, state := range []string{"conflict", "unknown", ""} {
		statuses[0].State = state
		if _, err := routeCommands(statuses); err == nil {
			t.Fatalf("accepted %s", state)
		}
	}
	statuses[0].State = "applied"
	statuses[1].Gateway = "192.168.50.1;touch /tmp/x"
	if _, err := routeCommands(statuses); err == nil {
		t.Fatal("accepted shell metacharacters")
	}
}

func TestLinuxRouteComparisonUsesExactEntryAndConservativeConflicts(t *testing.T) {
	command := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "ip" {
			return nil, errors.New("unexpected command")
		}
		if len(args) > 0 && args[0] == "-j" {
			return []byte(`[{"dst":"default","gateway":"192.168.50.1"},{"dst":"192.168.20.0/24","gateway":"192.168.50.1","dev":"eth1"},{"dst":"192.168.30.0/24","gateway":"192.168.50.2","dev":"eth1"},{"dst":"192.168.40.0/24","gateway":"192.168.50.1","table":"100"},{"dst":"192.168.60.0/24","nexthops":[{"gateway":"192.168.50.1"}]}]`), nil
		}
		return []byte("192.168.20.1 via 192.168.50.1 dev eth1 src 192.168.50.8\n"), nil
	}
	plans := []RoutePlan{{"192.168.20.0/24", "192.168.50.1"}, {"192.168.30.0/24", "192.168.50.1"}, {"192.168.40.0/24", "192.168.50.1"}, {"192.168.50.0/24", "192.168.50.1"}, {"192.168.60.0/24", "192.168.50.1"}}
	got, err := routeStatuses("linux", command, plans)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"applied", "conflict", "conflict", "missing", "conflict"} {
		if got[i].State != want {
			t.Fatalf("%d: %+v", i, got[i])
		}
	}
	if _, err := exactLinuxRoutes([]byte("null")); err == nil {
		t.Fatal("accepted null routing table")
	}
}

func TestLinuxRouteAddUsesArgvAndStopsOnError(t *testing.T) {
	var calls [][]string
	command := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return nil, errors.New("authentication canceled")
	}
	statuses := []RouteStatus{{Network: "192.168.20.0/24", Gateway: "192.168.50.1", State: "applied"}, {Network: "192.168.30.0/24", Gateway: "192.168.50.1", State: "missing"}, {Network: "192.168.40.0/24", Gateway: "192.168.50.1", State: "missing"}}
	if err := addLinuxRoutes(context.Background(), command, "/usr/sbin/ip", statuses); err == nil {
		t.Fatal("ignored failure")
	}
	want := [][]string{{"pkexec", "/usr/sbin/ip", "-4", "route", "add", "192.168.30.0/24", "via", "192.168.50.1"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("got %#v", calls)
	}
	calls = nil
	statuses[0].State = "conflict"
	if err := addLinuxRoutes(context.Background(), command, "/usr/sbin/ip", statuses); err == nil || len(calls) != 0 {
		t.Fatal("started with conflict")
	}
}
