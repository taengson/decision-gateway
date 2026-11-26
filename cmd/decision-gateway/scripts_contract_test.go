package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The scripts and their outputs live entirely in a disposable copy, never in dist
// in the source tree. Spaces exercise quoting in both scripts and arguments.
func TestUnixScriptContracts(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix script contracts require Linux or macOS")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("unsupported script architecture")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	source := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	wrapper, other := "linux", "macos"
	if runtime.GOOS == "darwin" {
		wrapper, other = other, wrapper
	}

	type fixture struct{ root, cwd, binDir, record, mock string }
	setup := func(t *testing.T) fixture {
		t.Helper()
		base := t.TempDir()
		f := fixture{root: filepath.Join(base, "repository with spaces"), cwd: filepath.Join(base, "working directory"), binDir: filepath.Join(base, "mock tools"), record: filepath.Join(base, "arguments.txt"), mock: filepath.Join(base, "mock gateway")}
		for _, dir := range []string{f.root, f.cwd, f.binDir} {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"scripts", "examples"} {
			err := filepath.WalkDir(filepath.Join(source, name), func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(source, path)
				if err != nil {
					return err
				}
				dst := filepath.Join(f.root, rel)
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return os.MkdirAll(dst, info.Mode().Perm())
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				return os.WriteFile(dst, data, info.Mode().Perm())
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		write := func(path, data string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(data), 0755); err != nil {
				t.Fatal(err)
			}
		}
		write(f.mock, "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$RECORD\"\nexit \"${MOCK_EXIT:-0}\"\n")
		write(filepath.Join(f.binDir, "go"), "#!/bin/sh\nif [ \"$1\" = version ]; then printf '%s\\n' 'go version go1.22.0 mock/arch'; exit 0; fi\n[ \"$1\" = build ] && [ \"$2\" = -o ] || exit 90\n[ \"${GOOS:-}\" = \"$EXPECT_OS\" ] && [ \"${GOARCH:-}\" = \"$EXPECT_ARCH\" ] && [ \"${CGO_ENABLED:-}\" = 0 ] && [ \"${GOTOOLCHAIN:-}\" = local ] || exit 91\ncp \"$MOCK_BINARY\" \"$3\" && chmod +x \"$3\"\n")
		return f
	}
	run := func(t *testing.T, f fixture, script string, exit int, extraEnv []string, args ...string) string {
		t.Helper()
		if (script == wrapper+"/build.sh" || script == wrapper+"/run.sh") && (len(args) == 0 || args[0] != "--help") {
			args = append([]string{"--cli"}, args...)
		}
		cmd := exec.Command(filepath.Join(f.root, "scripts", script), args...)
		cmd.Dir = f.cwd
		cmd.Env = append(os.Environ(), "PATH="+f.binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "RECORD="+f.record, "MOCK_BINARY="+f.mock, "EXPECT_OS="+runtime.GOOS, "EXPECT_ARCH="+runtime.GOARCH)
		cmd.Env = append(cmd.Env, extraEnv...)
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				code = e.ExitCode()
			} else {
				t.Fatalf("%s: %v", script, err)
			}
		}
		if code != exit {
			t.Fatalf("%s %q: exit %d, want %d; output: %s", script, args, code, exit, out)
		}
		return string(out)
	}
	assertArgs := func(t *testing.T, f fixture, want ...string) {
		t.Helper()
		data, err := os.ReadFile(f.record)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("arguments = %q, want %q", got, want)
		}
	}
	contains := func(t *testing.T, output, text string) {
		t.Helper()
		if !strings.Contains(strings.ToLower(output), strings.ToLower(text)) {
			t.Fatalf("output %q does not contain %q", output, text)
		}
	}

	t.Run("OS run defaults to desktop", func(t *testing.T) {
		f := setup(t)
		out := filepath.Join(f.root, "dist", "desktop", runtime.GOOS+"-"+runtime.GOARCH)
		if runtime.GOOS == "darwin" {
			out = filepath.Join(out, "Decision Gateway.app", "Contents", "MacOS")
		}
		if err := os.MkdirAll(out, 0755); err != nil {
			t.Fatal(err)
		}
		binary, err := os.ReadFile(f.mock)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "decision-gateway-desktop"), binary, 0755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(filepath.Join(f.root, "scripts", wrapper, "run.sh"))
		cmd.Env = append(os.Environ(), "RECORD="+f.record)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("desktop launch: %s: %v", output, err)
		}
		data, err := os.ReadFile(f.record)
		if err != nil || string(data) != "\n" {
			t.Fatalf("unexpected desktop arguments: %q, %v", data, err)
		}
	})

	for _, build := range []string{wrapper + "/build.sh"} {
		t.Run("build and run/"+build, func(t *testing.T) {
			f := setup(t)
			out := run(t, f, build, 0, nil)
			binary := filepath.Join(f.root, "dist", runtime.GOOS+"-"+runtime.GOARCH, "decision-gateway")
			contains(t, out, binary)
			for _, script := range []string{wrapper + "/run.sh"} {
				out = run(t, f, script, 0, nil)
				contains(t, out, "local demo")
				assertArgs(t, f, "-config", filepath.Join(f.root, "examples", "config.loopback.json"))
				run(t, f, script, 0, nil, "--check")
				assertArgs(t, f, "-config", filepath.Join(f.root, "examples", "config.loopback.json"), "-check")
			}
		})
	}
	t.Run("explicit relative paths and exit code", func(t *testing.T) {
		f := setup(t)
		config := "custom config.json"
		if err := os.WriteFile(filepath.Join(f.cwd, config), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		binary := "custom binary"
		data, err := os.ReadFile(f.mock)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.cwd, binary), data, 0755); err != nil {
			t.Fatal(err)
		}
		for _, script := range []string{wrapper + "/run.sh"} {
			out := run(t, f, script, 23, []string{"MOCK_EXIT=23"}, "--binary", binary, "--check", config)
			if strings.Contains(strings.ToLower(out), "local demo") {
				t.Fatalf("explicit config selected default: %s", out)
			}
			assertArgs(t, f, "-config", config, "-check")
		}
	})
	t.Run("errors and help", func(t *testing.T) {
		f := setup(t)
		for _, script := range []string{wrapper + "/run.sh"} {
			contains(t, run(t, f, script, 0, nil, "--help"), "usage")
			contains(t, run(t, f, script, 1, nil, "--binary"), "binary")
			contains(t, run(t, f, script, 1, nil, "--unknown"), "option")
			contains(t, run(t, f, script, 1, nil, "one", "two"), "configuration")
			contains(t, run(t, f, script, 1, nil, "missing config"), "missing config")
			contains(t, run(t, f, script, 1, nil), "build")
			contains(t, run(t, f, script, 1, nil, "--binary", "missing binary"), "missing binary")
		}
		for _, script := range []string{wrapper + "/build.sh"} {
			contains(t, run(t, f, script, 0, nil, "--help"), "usage")
			contains(t, run(t, f, script, 1, nil, "--unknown"), "usage")
			contains(t, run(t, f, script, 1, nil, "extra"), "usage")
		}
		if err := os.Remove(filepath.Join(f.root, "examples", "config.loopback.json")); err != nil {
			t.Fatal(err)
		}
		out := run(t, f, wrapper+"/run.sh", 1, nil, "--binary", "missing binary")
		contains(t, out, "config.loopback.json") // config errors precede binary errors
		if strings.Contains(out, "missing binary") {
			t.Fatalf("binary checked before configuration: %s", out)
		}
	})
	t.Run("other OS wrapper rejects host", func(t *testing.T) {
		f := setup(t)
		for _, script := range []string{other + "/build.sh", other + "/run.sh"} {
			contains(t, run(t, f, script, 1, nil), "requires")
		}
	})
	t.Run("default config real CLI check", func(t *testing.T) {
		f := setup(t)
		binary := filepath.Join(t.TempDir(), "real gateway")
		cmd := exec.Command("go", "build", "-o", binary, "./cmd/decision-gateway")
		cmd.Dir = source
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build real CLI: %v: %s", err, out)
		}
		run(t, f, wrapper+"/run.sh", 0, nil, "--binary", binary, "--check")
		t.Run("default startup on port 4040", func(t *testing.T) {
			dist := filepath.Join(f.root, "dist", runtime.GOOS+"-"+runtime.GOARCH)
			if err := os.MkdirAll(dist, 0755); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dist, "decision-gateway"), data, 0755); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:4040")
			if err != nil {
				t.Skipf("port 4040 unavailable; existing processes are untouched: %v", err)
			}
			listener.Close()
			cmd := exec.Command(filepath.Join(f.root, "scripts", wrapper, "run.sh"), "--cli")
			cmd.Dir = f.cwd
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				select {
				case err := <-done:
					done <- err
					t.Fatalf("gateway exited before startup: %v", err)
				default:
				}
				conn, err := net.DialTimeout("tcp", "127.0.0.1:4040", 100*time.Millisecond)
				if err == nil {
					conn.Close()
					return
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Fatal("gateway did not start listening within five seconds")
		})
	})
}

// TestLinuxModelScriptContract exercises scripts/linux/model.sh against mock
// container runtimes and a mock vllm-sr CLI without any network install or
// real model download. The emulation value lets the Linux-only contract run
// on other Unix hosts; on Linux itself it is redundant.
func TestLinuxModelScriptContract(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Linux model script contract requires Linux or macOS")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	source := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	base := t.TempDir()
	root := filepath.Join(base, "repository with spaces")
	tools := filepath.Join(base, "mock tools")
	dockerBin := filepath.Join(base, "docker bin")
	podmanBin := filepath.Join(base, "podman bin")
	// Only an explicit allow-list of host utilities is reachable; a real
	// docker or podman on the developer machine must never be visible.
	sysbin := filepath.Join(base, "host tools")
	vllmRecord := filepath.Join(base, "vllm.txt")
	runtimeRecord := filepath.Join(base, "runtimes.txt")
	bashRecord := filepath.Join(base, "bash.txt")
	forbidden := filepath.Join(base, "forbidden.txt")
	for _, dir := range []string{root, tools, dockerBin, podmanBin, sysbin} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"awk", "mktemp", "rm", "mkdir", "basename", "dirname", "uname"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("host utility %s unavailable: %v", name, err)
		}
		if err := os.Symlink(path, filepath.Join(sysbin, name)); err != nil {
			t.Fatal(err)
		}
	}
	scripts := filepath.Join(source, "scripts")
	if err := filepath.WalkDir(scripts, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(dst, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, info.Mode().Perm())
	}); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	runtimeMock := `#!/bin/sh
name=$(basename "$0")
printf '%s %s\n' "$name" "$*" >> "$RUNTIME_RECORD"
case "$name" in
  docker) fail=${MOCK_FAIL_DOCKER_INFO:-};;
  podman) fail=${MOCK_FAIL_PODMAN_INFO:-};;
esac
if [ "$1" = info ] && [ -n "$fail" ]; then exit 1; fi
case "$*" in
  *"ps --filter"*) printf '%s\n' "${MOCK_PS_NAMES:-}"; exit 0;;
  *"info --format {{.MemTotal}}"*) printf '%s\n' "${MOCK_DOCKER_MEM:-16106127360}"; exit 0;;
  *"info --format {{.Host.MemTotal}}"*) printf '%s\n' "${MOCK_PODMAN_MEM:-8589934592}"; exit 0;;
  *"context show"*) printf '%s\n' default; exit 0;;
esac
exit 0
`
	write(filepath.Join(dockerBin, "docker"), runtimeMock)
	write(filepath.Join(podmanBin, "podman"), runtimeMock)
	write(filepath.Join(tools, "vllm-sr"), `#!/bin/sh
printf 'vllm-sr %s|XDG_STATE_HOME=%s|VLLM_SRUN_READY_TIMEOUT=%s|CONTAINER_RUNTIME=%s\n' "$*" "${XDG_STATE_HOME:-}" "${VLLM_SRUN_READY_TIMEOUT:-}" "${CONTAINER_RUNTIME:-}" >> "$VLLM_RECORD"
if [ "$1" = serve ] && [ "$2" = --help ]; then if [ -n "${MOCK_SERVE_HELP_FAIL:-}" ]; then exit 1; fi; printf '%s\n' "${MOCK_SERVE_HELP-support --container-runtime RUNTIME Select container runtime}"; exit 0; fi
exit 0
`)
	write(filepath.Join(tools, "curl"), `#!/bin/sh
out=
prev=
for arg in "$@"; do [ "$prev" = -o ] && out=$arg; prev=$arg; done
[ -n "$out" ] || exit 2
printf '%s\n' 'printf installed\n' > "$out"
`)
	write(filepath.Join(tools, "bash"), `#!/bin/sh
printf 'bash %s\n' "$*" >> "$BASH_RECORD"
`)
	write(filepath.Join(tools, "python3"), "#!/bin/sh\nexit 0\n")
	for _, name := range []string{"sudo", "colima", "systemctl", "service", "launchctl", "brew", "apt-get", "dnf"} {
		write(filepath.Join(tools, name), "#!/bin/sh\nprintf '%s %s\\n' \""+name+"\" \"$*\" >> \"$FORBIDDEN_RECORD\"\nexit 77\n")
	}
	readRecord := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
	resetRecords := func() {
		t.Helper()
		for _, path := range []string{vllmRecord, runtimeRecord, bashRecord, forbidden} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
	assertNoSystemChanges := func(t *testing.T) {
		t.Helper()
		if data := readRecord(forbidden); data != "" {
			t.Fatalf("the script must never touch package managers, daemons or sudo: %s", data)
		}
	}
	// run executes scripts/linux/model.sh the same way the app does. The
	// ambient CONTAINER_RUNTIME is stripped so every test controls it.
	runForPlatform := func(t *testing.T, platform string, want int, dockerInstalled, podmanInstalled bool, extraEnv []string, args ...string) string {
		t.Helper()
		dirs := []string{tools}
		if dockerInstalled {
			dirs = append(dirs, dockerBin)
		}
		if podmanInstalled {
			dirs = append(dirs, podmanBin)
		}
		dirs = append(dirs, sysbin)
		path := strings.Join(dirs, string(os.PathListSeparator))
		env := make([]string, 0, 8+len(extraEnv))
		for _, item := range os.Environ() {
			if strings.HasPrefix(item, "CONTAINER_RUNTIME=") {
				continue
			}
			env = append(env, item)
		}
		env = append(env, "PATH="+path, "DECISION_GATEWAY_MODEL_OS=linux", "VLLM_RECORD="+vllmRecord, "RUNTIME_RECORD="+runtimeRecord, "BASH_RECORD="+bashRecord, "FORBIDDEN_RECORD="+forbidden)
		env = append(env, extraEnv...)
		cmd := exec.Command("/bin/sh", append([]string{filepath.Join(root, "scripts", platform, "model.sh")}, args...)...)
		cmd.Dir = filepath.Join(base, "somewhere else")
		if err := os.MkdirAll(cmd.Dir, 0755); err != nil {
			t.Fatal(err)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				code = e.ExitCode()
			} else {
				t.Fatalf("%v: %s", err, out)
			}
		}
		if code != want {
			t.Fatalf("%v: exit %d, want %d; output: %s", args, code, want, out)
		}
		return string(out)
	}
	run := func(t *testing.T, want int, dockerInstalled, podmanInstalled bool, extraEnv []string, args ...string) string {
		return runForPlatform(t, "linux", want, dockerInstalled, podmanInstalled, extraEnv, args...)
	}
	stateRoot := filepath.Join(root, "models", "runtime-state")
	cacheDir := func(modelDir string) string {
		return filepath.Join(stateRoot, "vllm-sr", "engine", modelDir, "models")
	}
	makeCache := func(t *testing.T, modelDir string) {
		t.Helper()
		parent := filepath.Dir(cacheDir(modelDir))
		if err := os.RemoveAll(parent); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(cacheDir(modelDir), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir(modelDir), "weights.bin"), []byte("weights"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("status prefers docker and never touches the other runtime", func(t *testing.T) {
		resetRecords()
		run(t, 0, true, true, nil, "status")
		if lines := readRecord(vllmRecord); !strings.Contains(lines, "vllm-sr status") {
			t.Fatalf("vllm record: %s", lines)
		}
		used := readRecord(runtimeRecord)
		if !strings.Contains(used, "docker info") || strings.Contains(used, "podman") {
			t.Fatalf("runtime record: %s", used)
		}
		assertNoSystemChanges(t)
	})

	t.Run("podman substitutes when docker is absent", func(t *testing.T) {
		resetRecords()
		run(t, 0, false, true, nil, "status")
		used := readRecord(runtimeRecord)
		if !strings.Contains(used, "podman info") || strings.Contains(used, "docker") {
			t.Fatalf("runtime record: %s", used)
		}
		assertNoSystemChanges(t)
	})

	t.Run("explicit runtime wins with no fallback", func(t *testing.T) {
		resetRecords()
		run(t, 0, true, true, []string{"CONTAINER_RUNTIME=podman"}, "status")
		used := readRecord(runtimeRecord)
		if !strings.Contains(used, "podman info") || strings.Contains(used, "docker ") {
			t.Fatalf("runtime record: %s", used)
		}
		resetRecords()
		out := run(t, 1, false, true, []string{"CONTAINER_RUNTIME=docker"}, "status")
		if !strings.Contains(out, "설치되어 있지 않습니다") {
			t.Fatalf("explicit missing runtime must fail without falling back: %s", out)
		}
		if used := readRecord(runtimeRecord); strings.Contains(used, "podman") {
			t.Fatalf("no fallback to podman allowed: %s", used)
		}
		resetRecords()
		out = run(t, 1, true, true, []string{"CONTAINER_RUNTIME=nerdctl"}, "status")
		if !strings.Contains(out, "지원되지 않는 값") {
			t.Fatalf("explicit unsupported value: %s", out)
		}
		assertNoSystemChanges(t)
	})

	t.Run("start passes cpu options runtime and cache location", func(t *testing.T) {
		resetRecords()
		out := run(t, 0, true, true, []string{"CONTAINER_RUNTIME=podman", "MOCK_PODMAN_MEM=16106127360"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "컨테이너 런타임: podman") || !strings.Contains(out, "사용 가능 메모리") {
			t.Fatalf("memory line missing: %s", out)
		}
		lines := strings.Split(strings.TrimSpace(readRecord(vllmRecord)), "\n")
		last := lines[len(lines)-1]
		want := "vllm-sr serve vllm-sr/Decision-2.0-Kai-0.6B --engine --platform cpu --startup-timeout 7500 --recipe-env VLLM_SRUN_READY_TIMEOUT --container-runtime podman" +
			"|XDG_STATE_HOME=" + stateRoot + "|VLLM_SRUN_READY_TIMEOUT=2h|CONTAINER_RUNTIME=podman"
		if last != want {
			t.Fatalf("serve arguments =\n%q\nwant\n%q", last, want)
		}
		if !strings.Contains(out, cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")) {
			t.Fatalf("cache path missing from output: %s", out)
		}
		assertNoSystemChanges(t)
	})

	t.Run("start stops when memory is unknown or below minimum", func(t *testing.T) {
		resetRecords()
		out := run(t, 1, true, false, []string{"MOCK_DOCKER_MEM=10 GiB"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "확인할 수 없습니다") {
			t.Fatalf("unknown memory guidance missing: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "serve") {
			t.Fatalf("unknown memory must block serve: %s", readRecord(vllmRecord))
		}
		resetRecords()
		out = run(t, 1, true, false, []string{"MOCK_DOCKER_MEM=1073741824"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "메모리가 부족합니다") {
			t.Fatalf("minimum memory guidance missing: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "serve") {
			t.Fatalf("insufficient memory must block serve: %s", readRecord(vllmRecord))
		}
		assertNoSystemChanges(t)
	})

	t.Run("status is allowed while memory is unknown", func(t *testing.T) {
		resetRecords()
		run(t, 0, true, false, []string{"MOCK_DOCKER_MEM=unavailable"}, "status")
		if !strings.Contains(readRecord(vllmRecord), "vllm-sr status") {
			t.Fatalf("status must still run: %s", readRecord(vllmRecord))
		}
	})

	t.Run("start refuses unprovable runtime control even with a sole runtime", func(t *testing.T) {
		resetRecords()
		out := run(t, 1, true, true, []string{"MOCK_SERVE_HELP=usage: vllm-sr serve"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "지원하는지 확인하지 못했습니다") {
			t.Fatalf("unprovable runtime control must fail with an update notice: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "serve vllm-sr/") {
			t.Fatalf("serve must not run without runtime control: %s", readRecord(vllmRecord))
		}
		resetRecords()
		// A single installed runtime no longer grants a pass: control must be
		// proven, never delegated to vLLM-SR auto-detection.
		out = run(t, 1, true, false, []string{"MOCK_SERVE_HELP=usage: vllm-sr serve"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "지원하는지 확인하지 못했습니다") {
			t.Fatalf("sole runtime must still be refused: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "serve vllm-sr/") {
			t.Fatalf("serve must not run with an unverifiable sole runtime: %s", readRecord(vllmRecord))
		}
		resetRecords()
		// A failing help query is unverifiable and must fail closed too.
		out = run(t, 1, false, true, []string{"MOCK_SERVE_HELP_FAIL=1"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "지원하는지 확인하지 못했습니다") {
			t.Fatalf("a failing help query must be refused: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "serve vllm-sr/") {
			t.Fatalf("serve must not run after a failed help query: %s", readRecord(vllmRecord))
		}
		assertNoSystemChanges(t)
	})

	t.Run("proven runtime control is passed by option or environment", func(t *testing.T) {
		resetRecords()
		// The advertised CLI option is passed explicitly.
		run(t, 0, true, true, []string{"CONTAINER_RUNTIME=podman", "MOCK_PODMAN_MEM=16106127360"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		lines := strings.Split(strings.TrimSpace(readRecord(vllmRecord)), "\n")
		last := lines[len(lines)-1]
		if !strings.Contains(last, "--container-runtime podman") || !strings.Contains(last, "CONTAINER_RUNTIME=podman") {
			t.Fatalf("advertised option must be passed: %q", last)
		}
		resetRecords()
		// Only the documented environment form is advertised: the CLI option
		// must not be invented and the environment must carry the runtime.
		run(t, 0, true, true, []string{"CONTAINER_RUNTIME=podman", "MOCK_PODMAN_MEM=16106127360", "MOCK_SERVE_HELP=Set CONTAINER_RUNTIME to choose the container runtime"}, "start", "vllm-sr/Decision-2.0-Kai-0.6B")
		lines = strings.Split(strings.TrimSpace(readRecord(vllmRecord)), "\n")
		last = lines[len(lines)-1]
		if strings.Contains(last, "--container-runtime") {
			t.Fatalf("unadvertised CLI option must not be used: %q", last)
		}
		if !strings.Contains(last, "CONTAINER_RUNTIME=podman") {
			t.Fatalf("advertised environment form must carry the runtime: %q", last)
		}
		assertNoSystemChanges(t)
	})

	t.Run("status and stop refuse unprovable runtime control", func(t *testing.T) {
		resetRecords()
		out := run(t, 1, true, false, []string{"MOCK_SERVE_HELP=usage: vllm-sr serve"}, "status")
		if !strings.Contains(out, "지원하는지 확인하지 못했습니다") {
			t.Fatalf("status must refuse unprovable runtime control: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "vllm-sr status") {
			t.Fatalf("status must not run: %s", readRecord(vllmRecord))
		}
		resetRecords()
		out = run(t, 1, false, true, []string{"MOCK_SERVE_HELP=usage: vllm-sr serve"}, "stop")
		if !strings.Contains(out, "지원하는지 확인하지 못했습니다") {
			t.Fatalf("stop must refuse unprovable runtime control: %s", out)
		}
		if strings.Contains(readRecord(vllmRecord), "vllm-sr stop") {
			t.Fatalf("stop must not run: %s", readRecord(vllmRecord))
		}
		resetRecords()
		// Proven control keeps both paths working.
		run(t, 0, true, true, []string{"CONTAINER_RUNTIME=docker"}, "status")
		run(t, 0, true, true, []string{"CONTAINER_RUNTIME=docker"}, "stop")
		used := readRecord(vllmRecord)
		if !strings.Contains(used, "vllm-sr status") || !strings.Contains(used, "vllm-sr stop") {
			t.Fatalf("status/stop must run with proven control: %s", used)
		}
		if rt := readRecord(runtimeRecord); strings.Contains(rt, "podman") {
			t.Fatalf("explicit docker must not touch podman: %s", rt)
		}
		assertNoSystemChanges(t)
	})

	t.Run("connection failure gives guidance without switching", func(t *testing.T) {
		resetRecords()
		out := run(t, 1, true, false, []string{"MOCK_FAIL_DOCKER_INFO=1"}, "status")
		if !strings.Contains(out, "연결할 수 없습니다") {
			t.Fatalf("connection guidance missing: %s", out)
		}
		assertNoSystemChanges(t)
	})

	t.Run("delete refuses while a container runs", func(t *testing.T) {
		resetRecords()
		makeCache(t, "vllm-sr--Decision-2.0-Kai-0.6B")
		out := run(t, 1, true, true, []string{"MOCK_PS_NAMES=vllm-sr-router-container"}, "delete", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "먼저 종료") {
			t.Fatalf("running container refusal missing: %s", out)
		}
		if _, err := os.Stat(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); err != nil {
			t.Fatalf("cache must survive: %v", err)
		}
		assertNoSystemChanges(t)
	})

	t.Run("delete refuses when a runtime cannot be inspected", func(t *testing.T) {
		resetRecords()
		makeCache(t, "vllm-sr--Decision-2.0-Kai-0.6B")
		out := run(t, 1, true, true, []string{"MOCK_FAIL_PODMAN_INFO=1"}, "delete", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "확인하지 못했습니다") {
			t.Fatalf("inspection refusal missing: %s", out)
		}
		if _, err := os.Stat(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); err != nil {
			t.Fatalf("cache must survive: %v", err)
		}
		assertNoSystemChanges(t)
	})

	t.Run("delete refuses without any runtime", func(t *testing.T) {
		resetRecords()
		makeCache(t, "vllm-sr--Decision-2.0-Kai-0.6B")
		out := run(t, 1, false, false, nil, "delete", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "확인하지 못했습니다") {
			t.Fatalf("missing runtime refusal: %s", out)
		}
		if _, err := os.Stat(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); err != nil {
			t.Fatalf("cache must survive: %v", err)
		}
	})

	t.Run("delete rejects symlinked cache", func(t *testing.T) {
		resetRecords()
		target := filepath.Join(base, "elsewhere")
		if err := os.MkdirAll(target, 0755); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Dir(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B"))
		if err := os.RemoveAll(parent); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(parent, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); err != nil {
			t.Fatal(err)
		}
		out := run(t, 1, true, false, nil, "delete", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "심볼릭 링크") {
			t.Fatalf("symlink refusal missing: %s", out)
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("symlink target must survive: %v", err)
		}
	})

	t.Run("delete removes only the selected model cache", func(t *testing.T) {
		resetRecords()
		makeCache(t, "vllm-sr--Decision-1.0-Sol-2B")
		makeCache(t, "vllm-sr--Decision-2.0-Kai-0.6B")
		out := run(t, 0, true, false, nil, "delete", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "삭제 완료") {
			t.Fatalf("deletion notice missing: %s", out)
		}
		if _, err := os.Stat(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); !os.IsNotExist(err) {
			t.Fatalf("selected cache must be gone: %v", err)
		}
		if _, err := os.Stat(cacheDir("vllm-sr--Decision-1.0-Sol-2B")); err != nil {
			t.Fatalf("other model cache must survive: %v", err)
		}
		assertNoSystemChanges(t)
	})

	t.Run("colima and unknown actions are rejected", func(t *testing.T) {
		resetRecords()
		out := run(t, 1, true, false, nil, "start-colima")
		if !strings.Contains(out, "macOS에서만") {
			t.Fatalf("colima rejection missing: %s", out)
		}
		out = run(t, 1, true, false, nil, "configure-colima", "4", "10")
		if !strings.Contains(out, "macOS에서만") {
			t.Fatalf("colima configuration rejection missing: %s", out)
		}
		out = run(t, 1, true, false, nil, "rm-rf")
		if !strings.Contains(out, "사용법") {
			t.Fatalf("usage missing: %s", out)
		}
		out = run(t, 1, true, false, nil, "start", "evil/model")
		if !strings.Contains(out, "지원하지 않는 모델") {
			t.Fatalf("model rejection missing: %s", out)
		}
		assertNoSystemChanges(t)
	})

	t.Run("install runs the vllm-sr installer without container changes", func(t *testing.T) {
		resetRecords()
		out := run(t, 0, true, false, nil, "install")
		if !strings.Contains(out, "Docker나 Podman은 설치하지 않습니다") {
			t.Fatalf("install guidance missing: %s", out)
		}
		calls := readRecord(bashRecord)
		if !strings.Contains(calls, "bash ") || !strings.Contains(calls, "--channel dev --no-launch") {
			t.Fatalf("installer not invoked as expected: %s", calls)
		}
		if used := readRecord(runtimeRecord); used != "" {
			t.Fatalf("install must not touch container runtimes: %s", used)
		}
		assertNoSystemChanges(t)
	})

	t.Run("prepare-start reuses the installed runtime and starts the model", func(t *testing.T) {
		resetRecords()
		out := run(t, 0, true, true, []string{"CONTAINER_RUNTIME=docker", "MOCK_DOCKER_MEM=16106127360"}, "prepare-start", "vllm-sr/Decision-2.0-Kai-0.6B")
		if !strings.Contains(out, "설치된 vllm-sr 런타임을 사용합니다") || !strings.Contains(out, "모델 파일이 없으면") {
			t.Fatalf("prepare steps missing: %s", out)
		}
		if !strings.Contains(readRecord(vllmRecord), "vllm-sr serve vllm-sr/Decision-2.0-Kai-0.6B") {
			t.Fatalf("prepare-start must reach serve: %s", readRecord(vllmRecord))
		}
		assertNoSystemChanges(t)
	})
	for _, platform := range []string{"macos", "linux"} {
		t.Run(platform+"/default model", func(t *testing.T) {
			resetRecords()
			runForPlatform(t, platform, 0, true, false, nil, "start")
			if !strings.Contains(readRecord(vllmRecord), "vllm-sr serve vllm-sr/Vela-2.0-0.8B --engine --platform cpu") {
				t.Fatalf("wrong default model: %s", readRecord(vllmRecord))
			}
			assertNoSystemChanges(t)
		})
		for _, model := range []string{"vllm-sr/Vela-2.0-0.8B"} {
			t.Run(platform+"/"+model, func(t *testing.T) {
				modelDir := strings.ReplaceAll(model, "/", "--")
				for _, action := range []string{"start", "prepare-start"} {
					resetRecords()
					out := runForPlatform(t, platform, 0, true, false, nil, action, model)
					if !strings.Contains(readRecord(vllmRecord), "vllm-sr serve "+model+" --engine --platform cpu") || !strings.Contains(out, cacheDir(modelDir)) {
						t.Fatalf("CPU invocation/cache path missing: %s %s", out, readRecord(vllmRecord))
					}
					if !strings.Contains(out, "CPU에서는 요청마다 수초") {
						t.Fatalf("CPU latency guidance missing: %s", out)
					}
					assertNoSystemChanges(t)
				}
				resetRecords()
				runForPlatform(t, platform, 1, true, false, []string{"MOCK_DOCKER_MEM=3758096384"}, "start", model)
				if strings.Contains(readRecord(vllmRecord), "vllm-sr serve "+model) {
					t.Fatal("Vela must not start with less than 4 GiB")
				}
				makeCache(t, modelDir)
				makeCache(t, "vllm-sr--Decision-2.0-Kai-0.6B")
				resetRecords()
				runForPlatform(t, platform, 0, true, false, nil, "delete", model)
				if _, err := os.Stat(cacheDir(modelDir)); !os.IsNotExist(err) {
					t.Fatalf("selected cache remains: %v", err)
				}
				if _, err := os.Stat(cacheDir("vllm-sr--Decision-2.0-Kai-0.6B")); err != nil {
					t.Fatalf("Kai cache must survive: %v", err)
				}
				assertNoSystemChanges(t)
			})
		}
	}

}

func TestRemovedModelScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts require Unix")
	}
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	for _, platform := range []string{"macos", "linux"} {
		for _, model := range []string{"vllm-sr/Decision-1.0-Sol-2B", "vllm-sr/vela3-lite"} {
			for _, action := range []string{"start", "prepare-start", "delete"} {
				t.Run(platform+"/"+model+"/"+action, func(t *testing.T) {
					cmd := exec.Command("/bin/sh", filepath.Join(root, "scripts", platform, "model.sh"), action, model)
					cmd.Env = append(os.Environ(), "DECISION_GATEWAY_MODEL_OS=linux")
					out, err := cmd.CombinedOutput()
					if err == nil || !strings.Contains(string(out), "지원하지 않는 모델") {
						t.Fatalf("removed model must be rejected: %v %s", err, out)
					}
				})
			}
		}
	}
}
