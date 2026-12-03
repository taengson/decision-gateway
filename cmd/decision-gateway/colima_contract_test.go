package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMacColimaReadiness(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX scripts")
	}
	_, source, _, _ := runtime.Caller(0)
	script, err := os.ReadFile(filepath.Join(filepath.Dir(source), "../../scripts/macos/model.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		env    []string
		want   int
		marker string
		starts int
	}{
		{"cold start waits for docker", []string{"FAIL_PROBES=3"}, 0, "", 1},
		{"running VM is reused", []string{"FAIL_PROBES=3", "VM_RUNNING=1"}, 0, "", 0},
		{"docker stays unavailable", []string{"FAIL_PROBES=9999", "VM_RUNNING=1"}, 1, "[DG_COLIMA_DOCKER_NOT_READY]", 0},
		{"context changes during readiness", []string{"FAIL_PROBES=9999", "VM_RUNNING=1", "SWITCH_AFTER=2"}, 1, "[DG_DOCKER_CONTEXT_CHANGED]", 0},
		{"vm start fails", []string{"FAIL_PROBES=9999", "START_FAIL=1"}, 1, "[DG_COLIMA_START_FAILED]", 1},
		{"different context is untouched", []string{"FAIL_PROBES=9999", "OTHER_CONTEXT=1"}, 1, "선택한 컨테이너 런타임", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			scripts := filepath.Join(root, "scripts", "macos")
			for _, p := range []string{bin, scripts} {
				if err := os.MkdirAll(p, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(scripts, "model.sh"), script, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"dirname", "mkdir", "awk"} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			write("sleep", "exit 0\n")
			write("vllm-sr", "printf 'serve %s\\n' \"$*\" >> \"$CALLS\"\n")
			write("colima", `printf 'colima %s\n' "$*" >> "$CALLS"
case "$1" in
 status) [ "${VM_RUNNING:-}" = 1 ] ;;
 start) [ "${START_FAIL:-}" != 1 ] ;;
 *) exit 97 ;;
esac
`)
			write("docker", `n=0
[ ! -f "$PROBES" ] || read -r n < "$PROBES"
case "$*" in
 'context show') if [ "${OTHER_CONTEXT:-}" = 1 ] || { [ -n "${SWITCH_AFTER:-}" ] && [ "$n" -ge "$SWITCH_AFTER" ]; };then printf 'default\n';else printf 'colima\n';fi ;;
 'info --format {{.MemTotal}}') printf '10737418240\n' ;;
 'info') n=$((n+1)); printf '%s\n' "$n" > "$PROBES"; [ "$n" -gt "${FAIL_PROBES:-0}" ] ;;
 *) exit 98 ;;
esac
`)
			calls := filepath.Join(root, "calls")
			probes := filepath.Join(root, "probes")
			cmd := exec.Command("/bin/sh", filepath.Join(scripts, "model.sh"), "prepare-start", "vllm-sr/Decision-2.0-Kai-0.6B")
			cmd.Env = append([]string{"PATH=" + bin, "CONTAINER_RUNTIME=docker", "CALLS=" + calls, "PROBES=" + probes}, tc.env...)
			output, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				if exit, ok := err.(*exec.ExitError); ok {
					code = exit.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			if code != tc.want {
				t.Fatalf("exit %d: %s", code, output)
			}
			if tc.marker != "" && !strings.Contains(string(output), tc.marker) {
				t.Fatalf("missing final stage: %s", output)
			}
			recorded, _ := os.ReadFile(calls)
			if strings.Count(string(recorded), "colima start\n") != tc.starts {
				t.Fatalf("wrong VM startup: %s", recorded)
			}
			if strings.Contains(string(recorded), "colima stop") || strings.Contains(string(recorded), "delete") {
				t.Fatal("destructive recovery attempted")
			}
			if (tc.want == 0) != strings.Contains(string(recorded), "serve serve ") {
				t.Fatalf("serve contract: %s", recorded)
			}
			if tc.want == 0 && strings.Contains(string(output), "Colima의 Docker에 연결할 수 없습니다") {
				t.Fatalf("recoverable check emitted fatal-looking warning: %s", output)
			}
		})
	}
}
