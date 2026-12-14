package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// route.exe prints numeric IPv4 fields even when its headings and on-link label
// are localized. Only complete active-table rows have five fields.
type windowsRoute struct {
	Prefix  netip.Prefix
	Gateway string
	Local   netip.Addr
	Metric  int
}

func parseWindowsRoutes(data []byte) ([]windowsRoute, error) {
	routes := []windowsRoute{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 5 {
			continue
		}
		dst, e1 := netip.ParseAddr(fields[0])
		mask, e2 := netip.ParseAddr(fields[1])
		local, e3 := netip.ParseAddr(fields[3])
		metric, e4 := strconv.Atoi(fields[4])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || metric < 0 || !dst.Is4() || !mask.Is4() || !local.Is4() {
			continue
		}
		bits, total := net.IPMask(mask.AsSlice()).Size()
		if total != 32 {
			continue
		}
		gateway := ""
		if hop, err := netip.ParseAddr(fields[2]); err == nil && hop.Is4() {
			gateway = hop.String()
		}
		routes = append(routes, windowsRoute{Prefix: netip.PrefixFrom(dst, bits).Masked(), Gateway: gateway, Local: local, Metric: metric})
	}
	if len(routes) == 0 {
		return nil, errors.New("Windows IPv4 라우팅 테이블을 읽지 못했습니다")
	}
	return routes, nil
}

func windowsSystemExecutable(name string) string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", name)
}

func readWindowsRoutes(ctx context.Context, command routeCommand) ([]windowsRoute, error) {
	out, err := command(ctx, windowsSystemExecutable("route.exe"), "PRINT", "-4")
	if err != nil {
		return nil, err
	}
	return parseWindowsRoutes(out)
}

func windowsInterface(local netip.Addr) (net.Interface, bool) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return net.Interface{}, false
	}
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addrs {
			prefix, err := netip.ParsePrefix(address.String())
			if err == nil && prefix.Addr() == local {
				return iface, true
			}
		}
	}
	return net.Interface{}, false
}

func selectWindowsRoute(routes []windowsRoute, ip netip.Addr) (windowsRoute, bool) {
	var best windowsRoute
	found, ambiguous := false, false
	for _, r := range routes {
		if !r.Prefix.Contains(ip) {
			continue
		}
		if !found || r.Prefix.Bits() > best.Prefix.Bits() || (r.Prefix.Bits() == best.Prefix.Bits() && r.Metric < best.Metric) {
			best, found, ambiguous = r, true, false
		} else if r.Prefix.Bits() == best.Prefix.Bits() && r.Metric == best.Metric && (r.Local != best.Local || r.Gateway != best.Gateway) {
			ambiguous = true
		}
	}
	return best, found && !ambiguous
}

func windowsGatewayOptions(routes []windowsRoute) []GatewayOption {
	result := []GatewayOption{}
	seen := map[string]bool{}
	for _, r := range routes {
		gateway, err := netip.ParseAddr(r.Gateway)
		if err != nil || !gateway.Is4() || !gateway.IsPrivate() {
			continue
		}
		iface, ok := windowsInterface(r.Local)
		if !ok || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		key := gateway.String() + "\x00" + iface.Name
		if !seen[key] {
			result = append(result, GatewayOption{Gateway: gateway.String(), Interface: iface.Name})
			seen[key] = true
		}
	}
	return result
}

func exactWindowsRoutes(routes []windowsRoute) map[string][]string {
	result := map[string][]string{}
	for _, r := range routes {
		if r.Prefix.Bits() == 0 {
			continue
		}
		gateway := r.Gateway
		if gateway == "" {
			gateway = "<conflict>"
		}
		key := r.Prefix.String()
		result[key] = append(result[key], gateway)
	}
	return result
}

// addWindowsRoutes only adds missing entries, after validating all inputs and
// selecting a unique active interface. UAC owns the elevation prompt.
func addWindowsRoutes(ctx context.Context, command routeCommand, statuses []RouteStatus, routes []windowsRoute) error {
	if _, err := routeCommands(statuses); err != nil {
		return err
	}
	gateways := windowsGatewayOptions(routes)
	for _, status := range statuses {
		if status.State != "missing" {
			continue
		}
		var names []string
		for _, g := range gateways {
			if g.Gateway == status.Gateway {
				names = append(names, g.Interface)
			}
		}
		if len(names) != 1 {
			return errors.New("게이트웨이에 해당하는 활성 인터페이스를 하나로 확인할 수 없습니다")
		}
		iface, err := net.InterfaceByName(names[0])
		if err != nil {
			return errors.New("네트워크 인터페이스를 확인할 수 없습니다")
		}
		prefix, err := netip.ParsePrefix(status.Network)
		if err != nil || !prefix.Addr().Is4() {
			return errors.New("대상 네트워크가 올바르지 않습니다")
		}
		mask := net.IP(net.CIDRMask(prefix.Bits(), 32)).String()
		// Values originate from normalized numeric IP/CIDR and an OS interface index.
		script := "$p=Start-Process -FilePath (Join-Path $env:SystemRoot 'System32\\route.exe') -ArgumentList 'ADD','" + prefix.Masked().Addr().String() + "','MASK','" + mask + "','" + status.Gateway + "','IF','" + strconv.Itoa(iface.Index) + "' -Verb RunAs -Wait -PassThru -WindowStyle Hidden; if ($null -eq $p) { exit 1 }; exit $p.ExitCode"
		powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if _, err := command(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", script); err != nil {
			return errors.New("관리자 인증이 취소됐거나 Windows 라우트 추가에 실패했습니다. 현재 경로를 다시 확인하세요")
		}
	}
	return nil
}
