package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type NetworkAddress struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
	CIDR      string `json:"cidr"`
	Loopback  bool   `json:"loopback"`
}

type NetworkInterfaceInfo struct {
	Name         string   `json:"name"`
	Up           bool     `json:"up"`
	Loopback     bool     `json:"loopback"`
	IPv4         []string `json:"ipv4"`
	AddressError bool     `json:"address_error"`
}

func describeInterface(iface net.Interface, addresses []net.Addr, addressErr error) NetworkInterfaceInfo {
	info := NetworkInterfaceInfo{Name: iface.Name, Up: iface.Flags&net.FlagUp != 0, Loopback: iface.Flags&net.FlagLoopback != 0, IPv4: []string{}, AddressError: addressErr != nil}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() && !prefix.Addr().IsUnspecified() {
			info.IPv4 = append(info.IPv4, prefix.String())
		}
	}
	sort.Strings(info.IPv4)
	return info
}

// NetworkInterfaces reports OS interface flags and IPv4 assignments, not
// physical link state or reachability.
func (s *Service) NetworkInterfaces() ([]NetworkInterfaceInfo, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("네트워크 인터페이스를 읽지 못했습니다")
	}
	result := make([]NetworkInterfaceInfo, 0, len(interfaces))
	for _, iface := range interfaces {
		addresses, addressErr := iface.Addrs()
		result = append(result, describeInterface(iface, addresses, addressErr))
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Loopback != result[j].Loopback {
			return !result[i].Loopback
		}
		if result[i].Up != result[j].Up {
			return result[i].Up
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}

// NetworkAddresses reports addresses currently assigned to active interfaces.
func (s *Service) NetworkAddresses() ([]NetworkAddress, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("네트워크 인터페이스를 읽지 못했습니다")
	}
	addresses := []NetworkAddress{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		list, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range list {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() {
				continue
			}
			ip := p.Addr()
			if !ip.IsPrivate() && !ip.IsLoopback() {
				continue
			}
			addresses = append(addresses, NetworkAddress{Interface: iface.Name, Address: ip.String(), CIDR: p.String(), Loopback: ip.IsLoopback()})
		}
	}
	sort.Slice(addresses, func(i, j int) bool {
		if addresses[i].Loopback != addresses[j].Loopback {
			return !addresses[i].Loopback
		}
		if addresses[i].Interface != addresses[j].Interface {
			return addresses[i].Interface < addresses[j].Interface
		}
		return addresses[i].Address < addresses[j].Address
	})
	return addresses, nil
}

type RoutePlan struct {
	Network string `json:"network"`
	Gateway string `json:"gateway"`
}

type DefaultRoute struct {
	Interface string `json:"interface"`
	Gateway   string `json:"gateway"`
	Scoped    bool   `json:"scoped"`
}

// GatewayOption is a next hop observed in the operating system routing table.
// It is not a discovery of every router reachable on a local subnet.
type GatewayOption struct {
	Gateway   string `json:"gateway"`
	Interface string `json:"interface"`
}

func parseNetworkGateways(goos string, data []byte) ([]GatewayOption, error) {
	var candidates []GatewayOption
	switch goos {
	case "darwin":
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) >= 4 && strings.Contains(f[2], "U") && strings.Contains(f[2], "G") {
				candidates = append(candidates, GatewayOption{Gateway: f[1], Interface: f[3]})
			}
		}
	case "linux":
		var routes []struct {
			Gateway string   `json:"gateway"`
			Dev     string   `json:"dev"`
			Type    string   `json:"type"`
			Flags   []string `json:"flags"`
		}
		if err := json.Unmarshal(data, &routes); err != nil || routes == nil {
			return nil, errors.New("라우트 목록 형식 오류")
		}
		for _, r := range routes {
			if r.Type != "" && r.Type != "unicast" {
				continue
			}
			linkDown := false
			for _, flag := range r.Flags {
				if flag == "linkdown" {
					linkDown = true
				}
			}
			if !linkDown {
				candidates = append(candidates, GatewayOption{Gateway: r.Gateway, Interface: r.Dev})
			}
		}
	default:
		return nil, errors.New("이 운영체제에서는 게이트웨이 조회를 지원하지 않습니다")
	}
	result := []GatewayOption{}
	seen := map[string]bool{}
	for _, item := range candidates {
		ip, err := netip.ParseAddr(item.Gateway)
		if err != nil || !ip.Is4() || !ip.IsPrivate() || item.Interface == "" {
			continue
		}
		item.Gateway = ip.String()
		key := item.Gateway + "\x00" + item.Interface
		if !seen[key] {
			seen[key] = true
			result = append(result, item)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Gateway == result[j].Gateway {
			return result[i].Interface < result[j].Interface
		}
		return result[i].Gateway < result[j].Gateway
	})
	return result, nil
}

// NetworkGateways returns configured IPv4 next hops on active interfaces.
func (s *Service) NetworkGateways() ([]GatewayOption, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var output []byte
	var err error
	if runtime.GOOS == "windows" {
		routes, err := readWindowsRoutes(ctx, systemRouteCommand)
		if err != nil {
			return nil, errors.New("현재 게이트웨이를 확인하지 못했습니다")
		}
		return windowsGatewayOptions(routes), nil
	}
	switch runtime.GOOS {
	case "darwin":
		output, err = systemRouteCommand(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet")
	case "linux":
		output, err = systemRouteCommand(ctx, "ip", "-j", "-4", "route", "show", "table", "all")
	default:
		return nil, errors.New("이 운영체제에서는 게이트웨이 조회를 지원하지 않습니다")
	}
	if err != nil {
		return nil, errors.New("현재 게이트웨이를 확인하지 못했습니다")
	}
	options, err := parseNetworkGateways(runtime.GOOS, output)
	if err != nil {
		return nil, errors.New("현재 게이트웨이를 확인하지 못했습니다")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("네트워크 인터페이스를 확인하지 못했습니다")
	}
	active := map[string]bool{}
	for _, iface := range interfaces {
		active[iface.Name] = iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0
	}
	filtered := make([]GatewayOption, 0, len(options))
	for _, option := range options {
		if active[option.Interface] {
			filtered = append(filtered, option)
		}
	}
	return filtered, nil
}

func parseDefaultRoutes(goos, output string) []DefaultRoute {
	routes := []DefaultRoute{}
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "default" {
			continue
		}
		if goos == "darwin" {
			if len(f) < 4 || !strings.Contains(f[2], "U") {
				continue
			}
			routes = append(routes, DefaultRoute{Interface: f[3], Gateway: f[1], Scoped: strings.Contains(f[2], "I")})
		} else if goos == "linux" {
			var route DefaultRoute
			for i := 1; i+1 < len(f); i++ {
				if f[i] == "dev" {
					route.Interface = f[i+1]
				}
				if f[i] == "via" {
					route.Gateway = f[i+1]
				}
			}
			if route.Interface != "" {
				routes = append(routes, route)
			}
		}
	}
	return routes
}

func (s *Service) DefaultNetworkRoutes() ([]DefaultRoute, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var output []byte
	var err error
	if runtime.GOOS == "windows" {
		entries, err := readWindowsRoutes(ctx, systemRouteCommand)
		if err != nil {
			return nil, errors.New("기본 경로를 확인하지 못했습니다")
		}
		routes := []DefaultRoute{}
		for _, entry := range entries {
			if entry.Prefix.Bits() != 0 {
				continue
			}
			if iface, ok := windowsInterface(entry.Local); ok {
				routes = append(routes, DefaultRoute{Interface: iface.Name, Gateway: entry.Gateway})
			}
		}
		return routes, nil
	}
	switch runtime.GOOS {
	case "darwin":
		output, err = systemRouteCommand(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet")
	case "linux":
		output, err = systemRouteCommand(ctx, "ip", "-4", "route", "show", "default")
	default:
		return nil, errors.New("이 운영체제에서는 기본 경로 조회를 지원하지 않습니다")
	}
	if err != nil {
		return nil, errors.New("기본 경로를 확인하지 못했습니다")
	}
	return parseDefaultRoutes(runtime.GOOS, string(output)), nil
}

type RouteStatus struct {
	Network         string `json:"network"`
	Gateway         string `json:"gateway"`
	State           string `json:"state"`
	Interface       string `json:"interface"`
	SelectedGateway string `json:"selected_gateway"`
	SelectedNetwork string `json:"selected_network"`
	Message         string `json:"message"`
}

var routePlansMu sync.Mutex

func normalizeRoutes(routes []RoutePlan) ([]RoutePlan, error) {
	if len(routes) > 50 {
		return nil, errors.New("라우트는 최대 50개까지 등록할 수 있습니다")
	}
	result := make([]RoutePlan, 0, len(routes))
	seen := map[string]bool{}
	for _, r := range routes {
		p, err := netip.ParsePrefix(strings.TrimSpace(r.Network))
		if err != nil || !p.Addr().Is4() || p.Bits() == 0 || p.Addr().IsMulticast() || p.Addr().IsLoopback() || p.Addr().IsUnspecified() {
			return nil, errors.New("대상 네트워크는 IPv4/CIDR 형식으로 입력하세요. 기본 경로는 사용할 수 없습니다")
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(r.Gateway))
		if err != nil || !ip.Is4() || !ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() {
			return nil, errors.New("게이트웨이는 사설 IPv4 주소로 입력하세요")
		}
		r = RoutePlan{Network: p.Masked().String(), Gateway: ip.String()}
		if seen[r.Network] {
			return nil, errors.New("같은 대상 네트워크가 중복되었습니다")
		}
		seen[r.Network] = true
		result = append(result, r)
	}
	return result, nil
}

func routePlanPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "decision-gateway-desktop", "network-routes.json"), nil
}
func loadRoutePlans(path string) ([]RoutePlan, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []RoutePlan{}, nil
	}
	if err != nil {
		return nil, errors.New("라우트 목록을 읽지 못했습니다")
	}
	if len(b) > 16384 {
		return nil, errors.New("라우트 목록이 너무 큽니다")
	}
	var p []RoutePlan
	if json.Unmarshal(b, &p) != nil {
		return nil, errors.New("라우트 목록 형식을 확인하세요")
	}
	return normalizeRoutes(p)
}
func (s *Service) RoutePlans() ([]RoutePlan, error) {
	routePlansMu.Lock()
	defer routePlansMu.Unlock()
	path, err := routePlanPath()
	if err != nil {
		return nil, err
	}
	return loadRoutePlans(path)
}
func (s *Service) SaveRoutePlans(plans []RoutePlan) ([]RoutePlan, error) {
	routePlansMu.Lock()
	defer routePlansMu.Unlock()
	plans, err := normalizeRoutes(plans)
	if err != nil {
		return nil, err
	}
	path, err := routePlanPath()
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, errors.New("라우트 목록을 저장하지 못했습니다")
	}
	b, err := json.MarshalIndent(plans, "", "  ")
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".routes-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return nil, errors.New("라우트 목록을 저장하지 못했습니다")
	}
	return plans, nil
}

type routeCommand func(context.Context, string, ...string) ([]byte, error)

func systemRouteCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}
func routeLookup(goos string, command routeCommand, address string) RouteStatus {
	status := RouteStatus{State: "unknown"}
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		status.Message = "확인할 IPv4 주소를 입력하세요"
		return status
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if goos == "windows" {
		routes, err := readWindowsRoutes(ctx, command)
		if err != nil {
			status.Message = "운영체제에서 경로를 확인하지 못했습니다"
			return status
		}
		selected, ok := selectWindowsRoute(routes, ip)
		if !ok {
			status.Message = "선택된 경로를 확실히 확인하지 못했습니다"
			return status
		}
		iface, ok := windowsInterface(selected.Local)
		if !ok {
			status.Message = "선택된 인터페이스를 확인하지 못했습니다"
			return status
		}
		status.State, status.Interface = "selected", iface.Name
		status.SelectedGateway, status.SelectedNetwork = selected.Gateway, selected.Prefix.String()
		return status
	}
	var out []byte
	switch goos {
	case "darwin":
		out, err = command(ctx, "/sbin/route", "-n", "get", ip.String())
	case "linux":
		out, err = command(ctx, "ip", "-4", "route", "get", ip.String())
	default:
		status.Message = "이 운영체제에서는 경로 조회를 지원하지 않습니다"
		return status
	}
	if err != nil {
		status.Message = "운영체제의 경로를 확인하지 못했습니다"
		return status
	}
	if goos == "darwin" {
		for _, line := range strings.Split(string(out), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "gateway":
				status.SelectedGateway = strings.TrimSpace(v)
			case "interface":
				status.Interface = strings.TrimSpace(v)
			case "destination":
				status.SelectedNetwork = strings.TrimSpace(v)
			}
		}
	} else {
		f := strings.Fields(string(out))
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "via" {
				status.SelectedGateway = f[i+1]
			}
			if f[i] == "dev" {
				status.Interface = f[i+1]
			}
		}
		if len(f) > 0 {
			status.SelectedNetwork = f[0]
		}
	}
	if status.Interface == "" {
		status.Message = "선택된 인터페이스를 확인하지 못했습니다"
		return status
	}
	status.State = "selected"
	return status
}
func (s *Service) LookupNetworkRoute(address string) RouteStatus {
	return routeLookup(runtime.GOOS, systemRouteCommand, address)
}

// exactDarwinRoutes parses static and other non-cloned IPv4 table entries; it
// never treats the route chosen for a destination as proof of an exact entry.
func exactDarwinRoutes(data string) map[string][]string {
	result := map[string][]string{}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] == "default" || !strings.Contains(f[2], "U") || strings.ContainsAny(f[2], "LW") {
			continue
		}
		addr, bits, has := strings.Cut(f[0], "/")
		parts := strings.Split(addr, ".")
		if len(parts) > 4 {
			continue
		}
		for len(parts) < 4 {
			parts = append(parts, "0")
		}
		addr = strings.Join(parts, ".")
		if !has {
			// BSD netstat omits a classful mask, e.g. 192.168.20
			// represents 192.168.20.0/24; H marks host routes.
			if strings.Contains(f[2], "H") {
				bits = "32"
			} else {
				first, err := strconv.Atoi(parts[0])
				if err != nil {
					continue
				}
				switch {
				case first < 128:
					bits = "8"
				case first < 192:
					bits = "16"
				default:
					bits = "24"
				}
			}
		}
		n, err := strconv.Atoi(bits)
		if err != nil || n < 1 || n > 32 {
			continue
		}
		p, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", addr, n))
		if err != nil || !p.Addr().Is4() {
			continue
		}
		result[p.Masked().String()] = append(result[p.Masked().String()], f[1])
	}
	return result
}
func routeStatuses(goos string, command routeCommand, plans []RoutePlan) ([]RouteStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var out []byte
	var err error
	var routes map[string][]string
	switch goos {
	case "darwin":
		out, err = command(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet")
		if err == nil {
			routes = exactDarwinRoutes(string(out))
		}
	case "linux":
		out, err = command(ctx, "ip", "-j", "-4", "route", "show", "table", "all")
		if err == nil {
			routes, err = exactLinuxRoutes(out)
		}
	case "windows":
		var entries []windowsRoute
		entries, err = readWindowsRoutes(ctx, command)
		if err == nil {
			routes = exactWindowsRoutes(entries)
		}
	default:
		return nil, errors.New("라우트 목록 비교 및 적용은 macOS와 Linux에서만 지원합니다")
	}
	if err != nil {
		return nil, errors.New("현재 라우트 목록을 읽지 못했습니다")
	}
	result := make([]RouteStatus, 0, len(plans))
	for _, p := range plans {
		info := routeLookup(goos, command, strings.Split(p.Network, "/")[0])
		info.Network = p.Network
		info.Gateway = p.Gateway
		entries := routes[p.Network]
		if info.State == "unknown" {
			// Do not imply the chosen path is usable when lookup failed.
		} else if len(entries) == 0 {
			info.State = "missing"
		} else if len(entries) == 1 && entries[0] == p.Gateway {
			info.State = "applied"
		} else {
			info.State = "conflict"
			info.Message = "같은 대상에 다른 경로가 있습니다. 기존 경로는 변경하지 않습니다."
		}
		result = append(result, info)
	}
	return result, nil
}

// exactLinuxRoutes treats routes in other tables, multipath and non-unicast
// routes as conflicts. A default or merely selected route is never an exact match.
func exactLinuxRoutes(data []byte) (map[string][]string, error) {
	var entries []struct {
		Dst      string          `json:"dst"`
		Gateway  string          `json:"gateway"`
		Table    json.RawMessage `json:"table"`
		Type     string          `json:"type"`
		Nexthops json.RawMessage `json:"nexthops"`
		Via      json.RawMessage `json:"via"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if entries == nil {
		return nil, errors.New("invalid route table")
	}
	routes := make(map[string][]string)
	for _, entry := range entries {
		if entry.Dst == "" || entry.Dst == "default" {
			continue
		}
		dst := entry.Dst
		if !strings.Contains(dst, "/") {
			dst += "/32"
		}
		prefix, err := netip.ParsePrefix(dst)
		if err != nil || !prefix.Addr().Is4() {
			continue
		}
		table := strings.Trim(string(entry.Table), `"`)
		gateway := entry.Gateway
		if (table != "" && table != "main" && table != "254") || (entry.Type != "" && entry.Type != "unicast") || len(entry.Nexthops) > 0 || len(entry.Via) > 0 || gateway == "" {
			gateway = "<conflict>"
		}
		routes[prefix.Masked().String()] = append(routes[prefix.Masked().String()], gateway)
	}
	return routes, nil
}

// addLinuxRoutes uses discrete argv entries and kernel add semantics; it never
// invokes a shell or replaces an existing route. Each add requires authorization.
func addLinuxRoutes(ctx context.Context, command routeCommand, ipPath string, statuses []RouteStatus) error {
	if _, err := routeCommands(statuses); err != nil {
		return err
	}
	for _, status := range statuses {
		if status.State != "missing" {
			continue
		}
		if _, err := command(ctx, "pkexec", ipPath, "-4", "route", "add", status.Network, "via", status.Gateway); err != nil {
			return errors.New("관리자 인증이 취소됐거나 Linux 라우트 추가에 실패했습니다. 이미 추가된 경로가 있을 수 있으니 현재 경로를 다시 확인하세요")
		}
	}
	return nil
}
func (s *Service) RouteStatuses(plans []RoutePlan) ([]RouteStatus, error) {
	plans, err := normalizeRoutes(plans)
	if err != nil {
		return nil, err
	}
	return routeStatuses(runtime.GOOS, systemRouteCommand, plans)
}

func routeCommands(statuses []RouteStatus) ([]string, error) {
	var commands []string
	for _, r := range statuses {
		if r.State == "conflict" {
			return nil, errors.New("기존 경로와 충돌합니다. 충돌 항목을 확인한 뒤 다시 적용하세요")
		}
		if r.State != "missing" && r.State != "applied" {
			return nil, errors.New("현재 경로를 확인하지 못했습니다. 네트워크 상태를 확인하세요")
		}
		if r.State == "missing" {
			plans, err := normalizeRoutes([]RoutePlan{{Network: r.Network, Gateway: r.Gateway}})
			if err != nil {
				return nil, err
			}
			commands = append(commands, "/sbin/route -n add -net "+plans[0].Network+" "+plans[0].Gateway)
		}
	}
	return commands, nil
}

// ApplySavedRoutes adds only missing exact routes from the saved list. A native
// macOS authorization prompt owns credentials. Existing routes are untouched.
func (s *Service) ApplySavedRoutes() ([]RouteStatus, error) {
	routePlansMu.Lock()
	defer routePlansMu.Unlock()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return nil, errors.New("이 운영체제에서는 라우트 적용을 지원하지 않습니다")
	}
	path, err := routePlanPath()
	if err != nil {
		return nil, err
	}
	plans, err := loadRoutePlans(path)
	if err != nil {
		return nil, err
	}
	statuses, err := routeStatuses(runtime.GOOS, systemRouteCommand, plans)
	if err != nil {
		return nil, err
	}
	commands, err := routeCommands(statuses)
	if err != nil {
		return nil, err
	}
	if len(commands) == 0 {
		return statuses, nil
	}
	if runtime.GOOS == "windows" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		routes, err := readWindowsRoutes(ctx, systemRouteCommand)
		if err != nil {
			return nil, errors.New("현재 라우트 목록을 읽지 못했습니다")
		}
		if err := addWindowsRoutes(ctx, systemRouteCommand, statuses, routes); err != nil {
			return nil, err
		}
		return routeStatuses(runtime.GOOS, systemRouteCommand, plans)
	}
	if runtime.GOOS == "linux" {
		ipPath, err := exec.LookPath("ip")
		if err != nil {
			return nil, errors.New("ip 명령을 찾을 수 없습니다. iproute2 설치를 확인하세요")
		}
		if _, err := exec.LookPath("pkexec"); err != nil {
			return nil, errors.New("관리자 인증을 위한 pkexec를 찾을 수 없습니다")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := addLinuxRoutes(ctx, systemRouteCommand, ipPath, statuses); err != nil {
			return nil, err
		}
		return routeStatuses(runtime.GOOS, systemRouteCommand, plans)
	}
	script := "set +e; " + strings.Join(commands, "; ") + "; exit 0"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", "do shell script "+strconv.Quote(script)+" with administrator privileges").Run()
	if err != nil {
		return nil, errors.New("관리자 인증이 취소됐거나 라우트 적용을 실행하지 못했습니다")
	}
	return routeStatuses(runtime.GOOS, systemRouteCommand, plans)
}
