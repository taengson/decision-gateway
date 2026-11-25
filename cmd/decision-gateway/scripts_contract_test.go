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
