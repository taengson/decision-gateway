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

func TestWindowsBuildPublishFailureRestoresPair(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	final := filepath.Join(dir, "current")
	if err := os.Mkdir(final, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"decision-gateway.exe", "decision-gateway-desktop.exe"} {
		if err := os.WriteFile(filepath.Join(final, name), []byte("previous "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "$ErrorActionPreference='Stop'; . " + quote(filepath.Join(root, "scripts", "windows", "common.ps1")) + "; $global:moveCount=0; function Move-Item { param($LiteralPath,$Destination,$ErrorAction); $global:moveCount++; Microsoft.PowerShell.Management\\Move-Item -LiteralPath $LiteralPath -Destination $Destination -ErrorAction Stop }; try { Publish-DesktopBuild -Staging " + quote(filepath.Join(dir, "missing")) + " -FinalOut " + quote(final) + " -Backup " + quote(filepath.Join(dir, "backup")) + "; exit 3 } catch { if ($global:moveCount -ne 3) { exit 4 }; exit 0 }"
	u := utf16.Encode([]rune(script))
	raw := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(raw))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("powershell: %v: %s", err, out)
	}
	for _, name := range []string{"decision-gateway.exe", "decision-gateway-desktop.exe"} {
		b, err := os.ReadFile(filepath.Join(final, name))
		if err != nil || string(b) != "previous "+name {
			t.Fatalf("previous %s was not restored: %q, %v", name, b, err)
		}
	}
}
