package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"decision-gateway/internal/events"
)

func TestManagementEventsAndParentEOF(t *testing.T) {
	dir := t.TempDir()
	binName := "gateway"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	config := filepath.Join(dir, "config.json")
	data := fmt.Sprintf(`{"listen":%q,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, address)
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	check := exec.Command(bin, "-config", config, "-check", "-events-json")
	out, err := check.Output()
	if err != nil {
		t.Fatal(err)
	}
	var e events.Event
	if err := json.Unmarshal(out, &e); err != nil || e.Type != "check" || e.Code != "valid" {
		t.Fatalf("invalid check event: %s %v", out, err)
	}
	vaultConfig := filepath.Join(dir, "vault-check.json")
	if err := os.WriteFile(vaultConfig, []byte(`{"mappings":[{"prefix":"/api","type":"api","target_url":"https://api.example.com","api_key_vault_ref":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	structure := exec.Command(bin, "-config", vaultConfig, "-check", "-check-structure", "-events-json")
	structureOut, structureErr := structure.Output()
	if structureErr != nil || json.Unmarshal(structureOut, &e) != nil || e.Code != "valid" {
		t.Fatalf("structure check required secret: %s %v", structureOut, structureErr)
	}
	unresolved := exec.Command(bin, "-config", vaultConfig, "-check", "-events-json")
	unresolvedOut, unresolvedErr := unresolved.Output()
	if unresolvedErr == nil || json.Unmarshal(unresolvedOut, &e) != nil || e.Code != "invalid_api_key" {
		t.Fatal("normal check accepted missing key")
	}
	unsafeStructure := exec.Command(bin, "-config", vaultConfig, "-check-structure")
	if unsafeStructure.Run() == nil {
		t.Fatal("structure-only configuration was allowed to start")
	}
	invalidConfig := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalidConfig, []byte(`{"mappings":[{"prefix":"/x","target_url":"http://example.com"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := exec.Command(bin, "-config", invalidConfig, "-check", "-events-json")
	out, err = invalid.Output()
	if err == nil || json.Unmarshal(out, &e) != nil || e.Type != "check" || e.Code != "invalid_target" {
		t.Fatalf("invalid configuration check event: %s %v", out, err)
	}
	// An already-bound listener must fail without publishing readiness.
	occupied, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	failed := exec.Command(bin, "-config", config, "-events-json")
	failedOut, failedErr := failed.Output()
	occupied.Close()
	if failedErr == nil {
		t.Fatal("occupied port unexpectedly succeeded")
	}
	if err := json.Unmarshal(failedOut, &e); err != nil || e.Type != "failed" || e.Code != "listen_in_use" {
		t.Fatalf("invalid bind failure event: %s %v", failedOut, err)
	}
	cmd := exec.Command(bin, "-config", config, "-events-json", "-parent-stdin")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	decoded := make(chan events.Event, 1)
	go func() {
		var event events.Event
		if json.NewDecoder(stdout).Decode(&event) == nil {
			decoded <- event
		}
	}()
	select {
	case e := <-decoded:
		if e.Type != "ready" {
			t.Fatalf("expected ready: %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ready event")
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent EOF did not stop child")
	}
}
