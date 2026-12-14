package main

import (
	"context"
	"testing"
	"time"
)

func TestWindowsNativeRoutesReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	routes, err := readWindowsRoutes(ctx, systemRouteCommand)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) == 0 {
		t.Fatal("empty Windows route table")
	}
	// Associate a route's local address with a Go network interface.
	for _, route := range routes {
		if iface, ok := windowsInterface(route.Local); ok && iface.Name != "" {
			return
		}
	}
	t.Fatal("could not associate any Windows route with a local interface")
}

func TestWindowsSaveRoutePlansWithoutApplying(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	s := &Service{}
	want := []RoutePlan{{Network: "192.168.42.0/24", Gateway: "192.168.1.1"}}
	if _, err := s.SaveRoutePlans(want); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRoutePlans(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.RoutePlans()
	if err != nil || len(got) != 1 || got[0] != want[0] {
		t.Fatalf("got %+v, %v", got, err)
	}
}
