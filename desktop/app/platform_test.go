package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func fakeGetenv(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func fakeLookPath(installed map[string]bool) func(string) (string, error) {
	return func(name string) (string, error) {
		if installed[name] {
			return "/usr/local/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
}

type recordedCall struct {
	name string
	args []string
}

type fakeCommand struct {
	calls   []recordedCall
	outputs map[string]string
	fail    map[string]bool
}

// fakeRunner matches on the command name plus its argument array. The
// argument array shape also proves commands are never assembled as shell text.
func (f *fakeCommand) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if deadline, ok := ctx.Deadline(); !ok || deadline.IsZero() {
		return nil, errors.New("runtime command must run with a deadline")
	}
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, recordedCall{name: name, args: args})
	for prefix, failed := range f.fail {
		if failed && strings.HasPrefix(key, prefix) {
			return nil, errors.New("simulated failure for " + prefix)
		}
	}
	return []byte(f.outputs[key]), nil
}

func TestToolSearchPath(t *testing.T) {
	got := toolSearchPath("darwin", "/usr/bin:/opt/homebrew/bin", "/Users/example")
	if got != "/usr/bin:/opt/homebrew/bin:/usr/local/bin:/Users/example/.local/bin" {
		t.Fatalf("unexpected macOS tool path: %q", got)
	}
	if got := toolSearchPath("linux", "/usr/bin", "/home/example"); got != "/usr/bin" {
		t.Fatalf("Linux path changed: %q", got)
	}
}

func TestPlatformScriptsDir(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "macos", "linux": "linux"} {
		got, err := platformScriptsDir(goos)
		if err != nil || got != want {
			t.Fatalf("%s: got %q %v, want %q", goos, got, err, want)
		}
	}
	if _, err := platformScriptsDir("windows"); err == nil {
		t.Fatal("unsupported OS must be rejected")
	}
}

func TestSupportedModelAction(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		for _, action := range []string{"install", "prepare-start", "start", "status", "stop", "delete"} {
			if err := supportedModelAction(goos, action); err != nil {
				t.Fatalf("%s %s: %v", goos, action, err)
			}
		}
		if err := supportedModelAction(goos, "rm -rf"); err == nil {
			t.Fatalf("%s: unknown action accepted", goos)
		}
	}
	for _, action := range []string{"configure-colima", "start-colima"} {
		if err := supportedModelAction("darwin", action); err != nil {
			t.Fatalf("darwin %s: %v", action, err)
		}
		if err := supportedModelAction("linux", action); err == nil {
			t.Fatalf("linux %s must be rejected", action)
		}
	}
	if err := supportedModelAction("windows", "start"); err == nil {
		t.Fatal("unsupported OS must reject actions before execution")
	}
}

func TestSelectContainerRuntime(t *testing.T) {
	both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
	onlyPodman := fakeLookPath(map[string]bool{"podman": true})
	none := fakeLookPath(map[string]bool{})
	for _, tc := range []struct {
		name     string
		env      map[string]string
		lookPath func(string) (string, error)
		want     runtimeSelection
		wantErr  string
	}{
		{"explicit docker", map[string]string{"CONTAINER_RUNTIME": "docker"}, both, runtimeSelection{"docker", runtimeSourceEnvironment}, ""},
		{"explicit podman", map[string]string{"CONTAINER_RUNTIME": "podman"}, both, runtimeSelection{"podman", runtimeSourceEnvironment}, ""},
		{"explicit unsupported", map[string]string{"CONTAINER_RUNTIME": "containerd"}, both, runtimeSelection{}, "지원되지 않는 값"},
		{"explicit missing has no fallback", map[string]string{"CONTAINER_RUNTIME": "docker"}, onlyPodman, runtimeSelection{}, "설치되어 있지 않습니다"},
		{"auto prefers docker", nil, both, runtimeSelection{"docker", runtimeSourceAuto}, ""},
		{"auto substitutes podman", nil, onlyPodman, runtimeSelection{"podman", runtimeSourceAuto}, ""},
		{"auto without either", nil, none, runtimeSelection{}, "컨테이너 런타임을 찾지 못했습니다"},
		{"blank value is auto", map[string]string{"CONTAINER_RUNTIME": "  "}, onlyPodman, runtimeSelection{"podman", runtimeSourceAuto}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectContainerRuntime(fakeGetenv(tc.env), tc.lookPath)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %+v %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestModelActionEnv(t *testing.T) {
	both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
	onlyPodman := fakeLookPath(map[string]bool{"podman": true})
	none := fakeLookPath(map[string]bool{})
	// The macOS unset case pins the script's own Docker/Colima default so
	// the process always sees exactly one explicit CONTAINER_RUNTIME value.
	if env, err := modelActionEnv("darwin", unpinnedSelector("darwin", fakeGetenv(nil), both)); err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=docker" {
		t.Fatalf("macOS unset must pin the default docker: %+v %v", env, err)
	}
	env, err := modelActionEnv("darwin", unpinnedSelector("darwin", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "podman"}), both))
	if err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=podman" {
		t.Fatalf("macOS explicit podman: %+v %v", env, err)
	}
	if _, err := modelActionEnv("darwin", unpinnedSelector("darwin", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "nerdctl"}), both)); err == nil {
		t.Fatal("explicit unsupported value must fail")
	}
	if _, err := modelActionEnv("linux", unpinnedSelector("linux", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "docker"}), onlyPodman)); err == nil {
		t.Fatal("explicit missing runtime must fail without fallback")
	}
	if env, err := modelActionEnv("linux", unpinnedSelector("linux", fakeGetenv(nil), onlyPodman)); err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=podman" {
		t.Fatalf("linux podman substitute: %+v %v", env, err)
	}
	if env, err := modelActionEnv("linux", unpinnedSelector("linux", fakeGetenv(nil), both)); err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=docker" {
		t.Fatalf("linux docker preference: %+v %v", env, err)
	}
	if _, err := modelActionEnv("linux", unpinnedSelector("linux", fakeGetenv(nil), none)); err == nil {
		t.Fatal("linux without any runtime must fail")
	}
	if _, err := modelActionEnv("windows", unpinnedSelector("windows", fakeGetenv(nil), both)); err == nil {
		t.Fatal("unsupported OS must fail")
	}
}

// The selection must actually reach the spawned model script process, even
// when the ambient environment carries a stale or different value.
func TestModelActionEnvReachesProcess(t *testing.T) {
	// Model management runs POSIX shell scripts; skip on hosts without /bin/sh.
	if runtime.GOOS == "windows" {
		t.Skip("model action shell scripts are Unix-only")
	}
	env, err := modelActionEnv("linux", unpinnedSelector("linux", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "podman"}), fakeLookPath(map[string]bool{"podman": true})))
	if err != nil {
		t.Fatal(err)
	}
	base := append(os.Environ(), "CONTAINER_RUNTIME=docker")
	if filtered := envWithContainerRuntime(base, nil); len(filtered) >= len(base) {
		t.Fatal("stale ambient CONTAINER_RUNTIME must be removed")
	}
	cmd := exec.Command("/bin/sh", "-c", "printf '%s' \"$CONTAINER_RUNTIME\"")
	cmd.Env = envWithContainerRuntime(base, env)
	out, err := cmd.Output()
	if err != nil || string(out) != "podman" {
		t.Fatalf("process env = %q, err %v", out, err)
	}
}

func TestParseContainerMemory(t *testing.T) {
	for _, tc := range []struct {
		output string
		bytes  int64
		known  bool
	}{
		{"8589934592\n", 8589934592, true},
		{"  1073741824  ", 1073741824, true},
		{"", 0, false},
		{"10 GiB", 0, false},
		{"0", 0, false},
		{"-5", 0, false},
		{"12 34", 0, false},
	} {
		got, known := parseContainerMemory([]byte(tc.output))
		if got != tc.bytes || known != tc.known {
			t.Fatalf("parse %q = %d %v, want %d %v", tc.output, got, known, tc.bytes, tc.known)
		}
	}
}

func TestDiagnoseContainerRuntime(t *testing.T) {
	allRuntimes := fakeLookPath(map[string]bool{"docker": true, "podman": true})
	t.Run("missing command", func(t *testing.T) {
		command := &fakeCommand{}
		got := diagnoseContainerRuntime(command.run, fakeLookPath(map[string]bool{}), runtimeSelection{Runtime: "docker", Source: runtimeSourceAuto})
		if got.CommandFound || got.Connected || !strings.Contains(got.Guidance, "설치") {
			t.Fatalf("%+v", got)
		}
		if len(command.calls) != 0 {
			t.Fatalf("no command may run when the runtime is not installed: %+v", command.calls)
		}
	})
	t.Run("selection without runtime", func(t *testing.T) {
		command := &fakeCommand{}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{})
		if got.CommandFound || got.Connected || got.Guidance == "" {
			t.Fatalf("%+v", got)
		}
		if len(command.calls) != 0 {
			t.Fatalf("no command may run: %+v", command.calls)
		}
	})
	t.Run("connection failure does not fall back", func(t *testing.T) {
		command := &fakeCommand{fail: map[string]bool{"docker info": true}}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{Runtime: "docker", Source: runtimeSourceAuto})
		if !got.CommandFound || got.Connected || got.MemoryKnown {
			t.Fatalf("%+v", got)
		}
		if !strings.Contains(got.Guidance, "자동 전환하지 않습니다") {
			t.Fatalf("guidance must forbid switching runtimes: %q", got.Guidance)
		}
		for _, call := range command.calls {
			if call.name == "podman" {
				t.Fatal("podman must not be probed after a docker failure")
			}
		}
	})
	t.Run("docker context and memory", func(t *testing.T) {
		command := &fakeCommand{outputs: map[string]string{
			"docker info":                        "ok",
			"docker context show":                "colima\n",
			"docker info --format {{.MemTotal}}": "10737418240",
		}}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{Runtime: "docker", Source: runtimeSourceEnvironment})
		if !got.Connected || !got.MemoryKnown || got.MemoryBytes != 10737418240 || got.Context != "colima" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("docker context is available while daemon is stopped", func(t *testing.T) {
		command := &fakeCommand{outputs: map[string]string{"docker context show": "colima\n"}, fail: map[string]bool{"docker info": true}}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{Runtime: "docker", Source: runtimeSourceAuto})
		if got.Connected || got.Context != "colima" {
			t.Fatalf("stopped Docker must retain selected context: %+v", got)
		}
	})
	t.Run("podman uses host template", func(t *testing.T) {
		command := &fakeCommand{outputs: map[string]string{
			"podman info": "ok",
			"podman info --format {{.Host.MemTotal}}": "8589934592",
		}}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{Runtime: "podman", Source: runtimeSourceAuto})
		if !got.Connected || !got.MemoryKnown || got.MemoryBytes != 8589934592 {
			t.Fatalf("%+v", got)
		}
		if got.Context != "" {
			t.Fatalf("podman must not report a docker context: %+v", got)
		}
		for _, call := range command.calls {
			if call.name != "podman" {
				t.Fatalf("only podman may be probed: %+v", call)
			}
		}
	})
	t.Run("unparseable memory is unknown not zero", func(t *testing.T) {
		command := &fakeCommand{outputs: map[string]string{
			"docker info":                        "ok",
			"docker context show":                "default",
			"docker info --format {{.MemTotal}}": "10 GiB",
		}}
		got := diagnoseContainerRuntime(command.run, allRuntimes, runtimeSelection{Runtime: "docker", Source: runtimeSourceAuto})
		if !got.Connected || got.MemoryKnown || got.MemoryBytes != 0 || !strings.Contains(got.Guidance, "확인할 수 없습니다") {
			t.Fatalf("%+v", got)
		}
	})
}

func TestPlatformInfoWith(t *testing.T) {
	command := &fakeCommand{outputs: map[string]string{
		"podman info": "ok",
		"podman info --format {{.Host.MemTotal}}": "6442450944",
	}}
	onlyPodmanPath := fakeLookPath(map[string]bool{"podman": true})
	got := platformInfoWith("linux", unpinnedSelector("linux", fakeGetenv(nil), onlyPodmanPath), onlyPodmanPath, command.run)
	if !got.Supported || got.Error != "" || got.OS != "linux" {
		t.Fatalf("%+v", got)
	}
	if got.ContainerRuntime != "podman" || got.RuntimeSource != runtimeSourceAuto || !got.Connected || !got.MemoryKnown || got.MemoryBytes != 6442450944 {
		t.Fatalf("%+v", got)
	}
	dockerPath := fakeLookPath(map[string]bool{"docker": true})
	if unsupported := platformInfoWith("windows", unpinnedSelector("windows", fakeGetenv(nil), dockerPath), dockerPath, command.run); unsupported.Supported || unsupported.Error == "" {
		t.Fatalf("unsupported OS must be reported, not treated as macOS: %+v", unsupported)
	}
	nonePath := fakeLookPath(map[string]bool{})
	missing := platformInfoWith("linux", unpinnedSelector("linux", fakeGetenv(nil), nonePath), nonePath, command.run)
	if !missing.Supported || missing.Error == "" || missing.Connected {
		t.Fatalf("missing runtime must surface guidance: %+v", missing)
	}
	// Regression: macOS without an explicit value stays on the script's
	// default Docker/Colima path even when podman is the only command found.
	onlyPodman := platformInfoWith("darwin", unpinnedSelector("darwin", fakeGetenv(nil), onlyPodmanPath), onlyPodmanPath, command.run)
	if !onlyPodman.Supported || onlyPodman.ContainerRuntime != "docker" || onlyPodman.CommandFound || onlyPodman.Connected {
		t.Fatalf("macOS default must remain Docker: %+v", onlyPodman)
	}
	bothPath := fakeLookPath(map[string]bool{"docker": true, "podman": true})
	macDefault := platformInfoWith("darwin", unpinnedSelector("darwin", fakeGetenv(nil), bothPath), bothPath, (&fakeCommand{outputs: map[string]string{
		"docker info":                        "ok",
		"docker context show":                "colima",
		"docker info --format {{.MemTotal}}": "10737418240",
	}}).run)
	if macDefault.ContainerRuntime != "docker" || !macDefault.Connected || macDefault.ContainerContext != "colima" {
		t.Fatalf("macOS Colima flow regression: %+v", macDefault)
	}
}

func TestModelPrerequisitesWith(t *testing.T) {
	command := &fakeCommand{outputs: map[string]string{
		"docker info":                        "ok",
		"docker context show":                "colima",
		"docker info --format {{.MemTotal}}": "16106127360",
	}}
	lookPath := fakeLookPath(map[string]bool{"docker": true, "vllm-sr": true})
	got := modelPrerequisitesWith("darwin", unpinnedSelector("darwin", fakeGetenv(nil), lookPath), lookPath, command.run, "vllm-sr/Decision-2.0-Kai-0.6B")
	if !got.Supported || got.OS != "darwin" || !got.RuntimeInstalled {
		t.Fatalf("%+v", got)
	}
	if !got.Connected || !got.MemoryKnown || got.ContainerContext != "colima" || got.ContainerRuntime != "docker" {
		t.Fatalf("%+v", got)
	}
	invalid := modelPrerequisitesWith("linux", unpinnedSelector("linux", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "nerdctl"}), lookPath), lookPath, command.run, "vllm-sr/Decision-2.0-Kai-0.6B")
	if !invalid.Supported || invalid.Connected || !strings.Contains(invalid.Guidance, "CONTAINER_RUNTIME") {
		t.Fatalf("%+v", invalid)
	}
	unsupported := modelPrerequisitesWith("windows", unpinnedSelector("windows", fakeGetenv(nil), lookPath), lookPath, command.run, "vllm-sr/Decision-2.0-Kai-0.6B")
	if unsupported.Supported || unsupported.OS != "windows" || unsupported.Guidance == "" {
		t.Fatalf("%+v", unsupported)
	}
}

func TestContainerMemoryWith(t *testing.T) {
	command := &fakeCommand{outputs: map[string]string{
		"podman info": "ok",
		"podman info --format {{.Host.MemTotal}}": "5368709120",
	}}
	podmanPath := fakeLookPath(map[string]bool{"podman": true})
	got, err := containerMemoryWith("linux", unpinnedSelector("linux", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "podman"}), podmanPath), podmanPath, command.run)
	if err != nil || got.Runtime != "podman" || got.Bytes != 5368709120 {
		t.Fatalf("%+v %v", got, err)
	}
	dockerPath := fakeLookPath(map[string]bool{"docker": true})
	if _, err := containerMemoryWith("linux", unpinnedSelector("linux", fakeGetenv(nil), dockerPath), dockerPath, (&fakeCommand{fail: map[string]bool{"docker info": true}}).run); err == nil {
		t.Fatal("connection failure must be an error")
	}
	unknown := &fakeCommand{outputs: map[string]string{
		"docker info":                        "ok",
		"docker context show":                "default",
		"docker info --format {{.MemTotal}}": "unavailable",
	}}
	if _, err := containerMemoryWith("linux", unpinnedSelector("linux", fakeGetenv(nil), dockerPath), dockerPath, unknown.run); err == nil {
		t.Fatal("unknown memory must be an error, never zero bytes")
	}
	if _, err := containerMemoryWith("windows", unpinnedSelector("windows", fakeGetenv(nil), dockerPath), dockerPath, command.run); err == nil {
		t.Fatal("unsupported OS must be rejected before any probe")
	}
}

func TestColimaGuard(t *testing.T) {
	if err := colimaGuard("darwin"); err != nil {
		t.Fatalf("darwin: %v", err)
	}
	if err := colimaGuard("linux"); err == nil {
		t.Fatal("Colima APIs must not run on Linux")
	}
}

func podmanReady() *fakeCommand {
	return &fakeCommand{outputs: map[string]string{
		"podman info": "ok",
		"podman info --format {{.Host.MemTotal}}": "8589934592",
	}}
}

func dockerReady() *fakeCommand {
	return &fakeCommand{outputs: map[string]string{
		"docker info":                        "ok",
		"docker context show":                "default",
		"docker info --format {{.MemTotal}}": "16106127360",
	}}
}

// The first successful selection is pinned for the app session: diagnostics,
// memory checks and every model action must keep using it even when the
// environment changes, and a failed selection must stay retryable.
func TestSessionPinnedRuntimeSelection(t *testing.T) {
	t.Run("failed selection is retryable then pinned", func(t *testing.T) {
		s := &Service{}
		none := fakeLookPath(map[string]bool{})
		if info := s.platformInfoFor("linux", fakeGetenv(nil), none, podmanReady().run); info.Connected || info.Error == "" {
			t.Fatalf("a failed selection must surface a clear error: %+v", info)
		}
		onlyPodman := fakeLookPath(map[string]bool{"podman": true})
		info := s.platformInfoFor("linux", fakeGetenv(nil), onlyPodman, podmanReady().run)
		if info.ContainerRuntime != "podman" || !info.Connected {
			t.Fatalf("retry after installing podman must succeed: %+v", info)
		}
	})

	t.Run("later docker install never moves the pinned podman", func(t *testing.T) {
		s := &Service{}
		onlyPodman := fakeLookPath(map[string]bool{"podman": true})
		if info := s.platformInfoFor("linux", fakeGetenv(nil), onlyPodman, podmanReady().run); info.ContainerRuntime != "podman" {
			t.Fatalf("%+v", info)
		}
		both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
		command := podmanReady()
		info := s.platformInfoFor("linux", fakeGetenv(nil), both, command.run)
		if info.ContainerRuntime != "podman" || !info.Connected {
			t.Fatalf("a new docker must not move the pinned runtime: %+v", info)
		}
		for _, call := range command.calls {
			if call.name != "podman" {
				t.Fatalf("docker must never be probed after pinning podman: %+v", call)
			}
		}
		env, err := s.modelActionEnvFor("linux", fakeGetenv(nil), both)
		if err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=podman" {
			t.Fatalf("status/stop/start env must keep podman: %+v %v", env, err)
		}
		mem, err := s.containerMemoryFor("linux", fakeGetenv(nil), both, podmanReady().run)
		if err != nil || mem.Runtime != "podman" {
			t.Fatalf("memory check must keep the pinned runtime: %+v %v", mem, err)
		}
	})

	t.Run("removed or unreachable pinned runtime never falls back", func(t *testing.T) {
		s := &Service{}
		both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
		if info := s.platformInfoFor("linux", fakeGetenv(nil), both, dockerReady().run); info.ContainerRuntime != "docker" {
			t.Fatalf("%+v", info)
		}
		dockerGone := fakeLookPath(map[string]bool{"podman": true})
		info := s.platformInfoFor("linux", fakeGetenv(nil), dockerGone, (&fakeCommand{}).run)
		if info.ContainerRuntime != "docker" || info.CommandFound || !strings.Contains(info.Guidance, "자동 전환하지 않습니다") {
			t.Fatalf("the pinned runtime must never switch when it disappears: %+v", info)
		}
		env, err := s.modelActionEnvFor("linux", fakeGetenv(nil), dockerGone)
		if err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=docker" {
			t.Fatalf("the script environment must keep the pinned runtime: %+v %v", env, err)
		}
		if _, err := s.containerMemoryFor("linux", fakeGetenv(nil), dockerGone, (&fakeCommand{}).run); err == nil {
			t.Fatal("a removed pinned runtime must error instead of switching")
		}
	})

	t.Run("concurrent first calls pin one runtime", func(t *testing.T) {
		s := &Service{}
		onlyPodman := fakeLookPath(map[string]bool{"podman": true})
		var wg sync.WaitGroup
		results := make([]runtimeSelection, 8)
		for i := range results {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				sel, err := s.pinRuntime("linux", fakeGetenv(nil), onlyPodman)
				if err != nil {
					t.Errorf("call %d: %v", i, err)
					return
				}
				results[i] = sel
			}(i)
		}
		wg.Wait()
		for _, sel := range results {
			if sel != (runtimeSelection{Runtime: "podman", Source: runtimeSourceAuto}) {
				t.Fatalf("concurrent first calls diverged: %+v", results)
			}
		}
	})

	t.Run("service instances are isolated", func(t *testing.T) {
		first, second := &Service{}, &Service{}
		onlyPodman := fakeLookPath(map[string]bool{"podman": true})
		if info := first.platformInfoFor("linux", fakeGetenv(nil), onlyPodman, podmanReady().run); info.ContainerRuntime != "podman" {
			t.Fatalf("%+v", info)
		}
		both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
		if info := second.platformInfoFor("linux", fakeGetenv(nil), both, dockerReady().run); info.ContainerRuntime != "docker" {
			t.Fatalf("a fresh service must select independently: %+v", info)
		}
	})

	t.Run("macOS default stays docker and explicit podman stays podman", func(t *testing.T) {
		defaulted := &Service{}
		both := fakeLookPath(map[string]bool{"docker": true, "podman": true})
		info := defaulted.platformInfoFor("darwin", fakeGetenv(nil), both, dockerReady().run)
		if info.ContainerRuntime != "docker" || info.RuntimeSource != runtimeSourceAuto || !info.Connected || info.ContainerContext != "default" {
			t.Fatalf("macOS Colima default regression: %+v", info)
		}
		env, err := defaulted.modelActionEnvFor("darwin", fakeGetenv(nil), both)
		if err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=docker" {
			t.Fatalf("macOS default must pin docker for the script: %+v %v", env, err)
		}
		// Even when podman appears later, the pinned macOS default stays docker.
		if env, err := defaulted.modelActionEnvFor("darwin", fakeGetenv(nil), both); err != nil || env[0] != "CONTAINER_RUNTIME=docker" {
			t.Fatalf("macOS pinned default changed: %+v %v", env, err)
		}
		explicit := &Service{}
		if env, err := explicit.modelActionEnvFor("darwin", fakeGetenv(map[string]string{"CONTAINER_RUNTIME": "podman"}), both); err != nil || len(env) != 1 || env[0] != "CONTAINER_RUNTIME=podman" {
			t.Fatalf("macOS explicit podman: %+v %v", env, err)
		}
		if explicit.runtimeSel != (runtimeSelection{Runtime: "podman", Source: runtimeSourceEnvironment}) {
			t.Fatalf("explicit podman must pin podman without mixing Colima: %+v", explicit.runtimeSel)
		}
	})

	t.Run("unsupported OS never pins", func(t *testing.T) {
		s := &Service{}
		docker := fakeLookPath(map[string]bool{"docker": true})
		if _, err := s.pinRuntime("windows", fakeGetenv(nil), docker); err == nil {
			t.Fatal("an unsupported OS must never pin a runtime")
		}
		if s.runtimePinned {
			t.Fatal("unsupported OS must not mark the session pinned")
		}
	})
}
