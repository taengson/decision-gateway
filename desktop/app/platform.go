package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// GUI launches may not inherit the shell's Homebrew or user tool paths.
// The darwin PATH is always built with POSIX semantics, never host-OS defaults.
func toolSearchPath(goos, current, home string) string {
	if goos != "darwin" {
		return current
	}
	parts := []string{}
	if current != "" {
		parts = strings.Split(current, ":")
	}
	home = strings.TrimRight(home, "/")
	userBin := ""
	if home != "" {
		userBin = home + "/.local/bin"
	}
	for _, path := range []string{"/opt/homebrew/bin", "/usr/local/bin", userBin} {
		if path == "" {
			continue
		}
		found := false
		for _, existing := range parts {
			if existing == path {
				found = true
				break
			}
		}
		if !found {
			parts = append(parts, path)
		}
	}
	return strings.Join(parts, ":")
}

const (
	containerRuntimeDocker   = "docker"
	containerRuntimePodman   = "podman"
	runtimeSourceEnvironment = "environment"
	runtimeSourceAuto        = "auto"
	runtimeProbeTimeout      = 5 * time.Second
)

// platformScriptsDir maps a supported operating system to its bundled model
// script directory. Unknown operating systems are rejected before anything runs.
func platformScriptsDir(goos string) (string, error) {
	switch goos {
	case "darwin":
		return "macos", nil
	case "linux":
		return "linux", nil
	}
	return "", fmt.Errorf("모델 관리가 지원되지 않는 운영체제입니다: %s", goos)
}

// supportedModelAction validates the action against the running operating
// system. Colima actions stay macOS-only so they never run on Linux.
func supportedModelAction(goos, action string) error {
	switch action {
	case "install", "prepare-start", "start", "status", "stop", "delete":
	case "configure-colima", "start-colima":
		if goos != "darwin" {
			return errors.New("Colima 관련 작업은 macOS에서만 사용할 수 있습니다")
		}
	default:
		return errors.New("지원하지 않는 작업입니다")
	}
	if _, err := platformScriptsDir(goos); err != nil {
		return err
	}
	return nil
}

type runtimeSelection struct {
	Runtime string
	Source  string
}

// selectContainerRuntime applies the agreed policy: an explicit
// CONTAINER_RUNTIME value wins, only docker and podman are allowed, the named
// runtime must be installed, and there is no fallback. When unset or empty,
// docker is preferred and podman is the substitute.
func selectContainerRuntime(getenv func(string) string, lookPath func(string) (string, error)) (runtimeSelection, error) {
	if explicit := strings.TrimSpace(getenv("CONTAINER_RUNTIME")); explicit != "" {
		if explicit != containerRuntimeDocker && explicit != containerRuntimePodman {
			return runtimeSelection{}, fmt.Errorf("CONTAINER_RUNTIME에 지원되지 않는 값이 설정되었습니다: %s. docker 또는 podman만 사용하세요.", explicit)
		}
		if _, err := lookPath(explicit); err != nil {
			return runtimeSelection{}, fmt.Errorf("명시한 컨테이너 런타임이 설치되어 있지 않습니다: %s. %s를 설치하거나 CONTAINER_RUNTIME을 다른 값으로 바꾼 뒤 다시 시도하세요.", explicit, explicit)
		}
		return runtimeSelection{Runtime: explicit, Source: runtimeSourceEnvironment}, nil
	}
	for _, name := range []string{containerRuntimeDocker, containerRuntimePodman} {
		if _, err := lookPath(name); err == nil {
			return runtimeSelection{Runtime: name, Source: runtimeSourceAuto}, nil
		}
	}
	return runtimeSelection{}, errors.New("컨테이너 런타임을 찾지 못했습니다. Docker 또는 Podman을 설치한 뒤 다시 시도하세요.")
}

// selectRuntimeForOS mirrors the script that would actually run: macOS keeps
// the default Docker/Colima path when no explicit value is set, while Linux
// applies the docker-preferred automatic selection.
func selectRuntimeForOS(goos string, getenv func(string) string, lookPath func(string) (string, error)) (runtimeSelection, error) {
	if goos == "darwin" && strings.TrimSpace(getenv("CONTAINER_RUNTIME")) == "" {
		return runtimeSelection{Runtime: containerRuntimeDocker, Source: runtimeSourceAuto}, nil
	}
	return selectContainerRuntime(getenv, lookPath)
}

// runtimeSelector resolves the runtime for the running app session. The
// unpinned helper recomputes on every call; the Service uses a pinned
// selector so the whole session shares one choice.
type runtimeSelector func() (runtimeSelection, error)

func unpinnedSelector(goos string, getenv func(string) string, lookPath func(string) (string, error)) runtimeSelector {
	return func() (runtimeSelection, error) {
		return selectRuntimeForOS(goos, getenv, lookPath)
	}
}

// pin freezes the first successful selection for this Service instance.
// Selection failures are not stored, so a later call can retry after the
// user installs a runtime. Once pinned, the value never changes and never
// falls back, even if the command disappears or another runtime appears:
// restarting the app is the only way to recompute it.
func (s *Service) pinRuntime(goos string, getenv func(string) string, lookPath func(string) (string, error)) (runtimeSelection, error) {
	if _, err := platformScriptsDir(goos); err != nil {
		return runtimeSelection{}, err
	}
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if s.runtimePinned {
		return s.runtimeSel, nil
	}
	sel, err := selectRuntimeForOS(goos, getenv, lookPath)
	if err != nil {
		return runtimeSelection{}, err
	}
	s.runtimeSel = sel
	s.runtimePinned = true
	return sel, nil
}

// pinnedSelector returns a runtimeSelector bound to this Service instance's
// session selection.
func (s *Service) pinnedSelector(goos string, getenv func(string) string, lookPath func(string) (string, error)) runtimeSelector {
	return func() (runtimeSelection, error) {
		return s.pinRuntime(goos, getenv, lookPath)
	}
}

// modelActionEnv returns the extra environment for the bundled model script
// process so the script and the app always use the same runtime. The pinned
// session selection is always passed explicitly, including the macOS default
// Docker/Colima path where the script would otherwise infer docker; an
// explicit CONTAINER_RUNTIME error always fails.
func modelActionEnv(goos string, selectRuntime runtimeSelector) ([]string, error) {
	if _, err := platformScriptsDir(goos); err != nil {
		return nil, err
	}
	sel, err := selectRuntime()
	if err != nil {
		return nil, err
	}
	return []string{"CONTAINER_RUNTIME=" + sel.Runtime}, nil
}

// modelActionEnvFor builds the script environment from this Service
// instance's pinned selection, so diagnostics and every model action in the
// app session share one runtime until the app is restarted.
func (s *Service) modelActionEnvFor(goos string, getenv func(string) string, lookPath func(string) (string, error)) ([]string, error) {
	return modelActionEnv(goos, s.pinnedSelector(goos, getenv, lookPath))
}

// envWithContainerRuntime appends the selected runtime and removes any stale
// ambient value so the script process can never observe two different
// CONTAINER_RUNTIME entries.
func envWithContainerRuntime(base, extra []string) []string {
	filtered := make([]string, 0, len(base)+len(extra))
	for _, item := range base {
		if strings.HasPrefix(item, "CONTAINER_RUNTIME=") {
			continue
		}
		filtered = append(filtered, item)
	}
	return append(filtered, extra...)
}

// runtimeCommand runs a runtime CLI with an argument array and a deadline.
// Commands are never assembled as shell strings.
type runtimeCommand func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultRuntimeCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// parseContainerMemory only accepts a plain byte count. A missing or malformed
// answer is reported as unknown instead of being turned into zero bytes.
func parseContainerMemory(output []byte) (int64, bool) {
	text := strings.TrimSpace(string(output))
	if text == "" {
		return 0, false
	}
	if strings.ContainsAny(text, " \t\n") {
		return 0, false
	}
	bytes, err := strconv.ParseInt(text, 10, 64)
	if err != nil || bytes <= 0 {
		return 0, false
	}
	return bytes, true
}

func containerMemoryTemplate(runtime string) string {
	if runtime == containerRuntimePodman {
		return "{{.Host.MemTotal}}"
	}
	return "{{.MemTotal}}"
}

type containerDiagnostics struct {
	Runtime      string `json:"runtime"`
	Source       string `json:"source"`
	CommandFound bool   `json:"command_found"`
	Connected    bool   `json:"connected"`
	Context      string `json:"context,omitempty"`
	MemoryBytes  int64  `json:"memory_bytes"`
	MemoryKnown  bool   `json:"memory_known"`
	Guidance     string `json:"guidance,omitempty"`
}

// diagnoseContainerRuntime checks command presence, connectivity, Docker
// context and memory with short deadlines. The reported memory is the
// container runtime allocation, not the host total.
func diagnoseContainerRuntime(command runtimeCommand, lookPath func(string) (string, error), sel runtimeSelection) containerDiagnostics {
	result := containerDiagnostics{Runtime: sel.Runtime, Source: sel.Source}
	if sel.Runtime == "" {
		result.Guidance = "컨테이너 런타임을 찾지 못했습니다. Docker 또는 Podman을 설치하고 새로고침으로 다시 확인하세요."
		return result
	}
	if _, err := lookPath(sel.Runtime); err != nil {
		result.Guidance = fmt.Sprintf("%s 명령을 찾을 수 없습니다. %s를 설치하고 새로고침으로 다시 확인하세요. 다른 런타임으로 자동 전환하지 않습니다.", sel.Runtime, sel.Runtime)
		return result
	}
	result.CommandFound = true
	if sel.Runtime == containerRuntimeDocker {
		ctx, cancel := context.WithTimeout(context.Background(), runtimeProbeTimeout)
		if out, err := command(ctx, sel.Runtime, "context", "show"); err == nil {
			result.Context = strings.TrimSpace(string(out))
		}
		cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), runtimeProbeTimeout)
	defer cancel()
	if _, err := command(ctx, sel.Runtime, "info"); err != nil {
		if sel.Runtime == containerRuntimePodman {
			result.Guidance = fmt.Sprintf("Podman에 연결할 수 없습니다. Podman 사용자 서비스와 rootless 권한을 확인한 뒤 다시 시도하세요. 다른 런타임으로 자동 전환하지 않습니다.")
		} else {
			result.Guidance = fmt.Sprintf("%s에 연결할 수 없습니다. %s를 실행 중으로 놓고 선택된 연결을 확인한 뒤 다시 시도하세요. 다른 런타임으로 자동 전환하지 않습니다.", sel.Runtime, sel.Runtime)
		}
		return result
	}
	result.Connected = true
	if out, err := command(ctx, sel.Runtime, "info", "--format", containerMemoryTemplate(sel.Runtime)); err == nil {
		result.MemoryBytes, result.MemoryKnown = parseContainerMemory(out)
	}
	if !result.MemoryKnown {
		result.Guidance = fmt.Sprintf("%s의 사용 가능 메모리를 확인할 수 없습니다. 런타임이 정상 실행 중인지 확인하고 새로고침으로 다시 시도하세요.", sel.Runtime)
	}
	return result
}

// PlatformInfo reports the running OS and the container runtime the app will
// use, so the GUI never has to guess the platform from the browser.
type PlatformInfo struct {
	OS               string `json:"os"`
	Supported        bool   `json:"supported"`
	ContainerRuntime string `json:"container_runtime"`
	RuntimeSource    string `json:"runtime_source"`
	CommandFound     bool   `json:"command_found"`
	Connected        bool   `json:"connected"`
	ContainerContext string `json:"container_context,omitempty"`
	MemoryBytes      int64  `json:"memory_bytes"`
	MemoryKnown      bool   `json:"memory_known"`
	Guidance         string `json:"guidance,omitempty"`
	Error            string `json:"error,omitempty"`
}

func (s *Service) PlatformInfo() PlatformInfo {
	return s.platformInfoFor(runtime.GOOS, os.Getenv, exec.LookPath, defaultRuntimeCommand)
}

// platformInfoFor diagnoses with this Service instance's pinned runtime so
// the GUI and every later model action observe the same choice.
func (s *Service) platformInfoFor(goos string, getenv func(string) string, lookPath func(string) (string, error), command runtimeCommand) PlatformInfo {
	return platformInfoWith(goos, s.pinnedSelector(goos, getenv, lookPath), lookPath, command)
}

func platformInfoWith(goos string, selectRuntime runtimeSelector, lookPath func(string) (string, error), command runtimeCommand) PlatformInfo {
	info := PlatformInfo{OS: goos}
	if _, err := platformScriptsDir(goos); err != nil {
		info.Error = err.Error()
		info.Guidance = "이 운영체제에서는 모델 관리를 사용할 수 없습니다."
		return info
	}
	info.Supported = true
	sel, err := selectRuntime()
	if err != nil {
		info.Error = err.Error()
		info.Guidance = err.Error()
		return info
	}
	diag := diagnoseContainerRuntime(command, lookPath, sel)
	info.ContainerRuntime = diag.Runtime
	info.RuntimeSource = diag.Source
	info.CommandFound = diag.CommandFound
	info.Connected = diag.Connected
	info.ContainerContext = diag.Context
	info.MemoryBytes = diag.MemoryBytes
	info.MemoryKnown = diag.MemoryKnown
	info.Guidance = diag.Guidance
	return info
}
