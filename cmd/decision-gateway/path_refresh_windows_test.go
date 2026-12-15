package main

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWindowsRefreshToolPathAfterInstall(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "$ErrorActionPreference='Stop'; . " + quote(filepath.Join(root, "scripts", "windows", "common.ps1")) + "; $env:PATH=" + quote(filepath.Join(os.Getenv("SystemRoot"), "System32")) + "; $env:ProgramFiles=" + quote(t.TempDir()) + "; if (Get-Command go -ErrorAction SilentlyContinue) { exit 2 }; Refresh-ToolPath -MachinePath " + quote(filepath.Dir(goBin)) + " -UserPath ''; if (-not (Test-GoVersion -MinimumMinor 22)) { exit 3 }; if (-not $env:PATH.StartsWith(" + quote(filepath.Join(os.Getenv("SystemRoot"), "System32")) + ")) { exit 4 }"
	u := utf16.Encode([]rune(script))
	raw := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(raw))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PATH refresh failed: %v: %s", err, out)
	}
}
