package desktop

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func binary(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gateway")
	c := exec.Command("go", "build", "-o", p, "./cmd/decision-gateway")
	c.Dir = ".."
	if out, e := c.CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	return p
}
func freePort(t *testing.T) string {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().String()
}
func config(addr string) Config {
	return Config{Listen: addr, Mappings: []Mapping{{Prefix: "/web", TargetURL: "http://127.0.0.1:1", Type: "web"}}}
}
func TestImportAndExport(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "source.json")
	raw := `{"listen":"127.0.0.1:8080","mappings":[{"prefix":"/api","target_url":"https://127.0.0.1:42","active":false,"type":"api","api_key_file":"key"}],"private":{"public_origin":"https://localhost:42","cert_file":"cert","key_file":"private-key","client_cidrs":["127.0.0.0/8"]}}`
	if e := os.WriteFile(src, []byte(raw), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Import(src, ""); e == nil {
		t.Fatal("TLS base not required")
	}
	c, e := Import(src, d)
	if e != nil {
		t.Fatal(e)
	}
	if c.Mappings[0].APIKeyFile != filepath.Join(d, "key") || c.Private.KeyFile != filepath.Join(d, "private-key") || *c.Mappings[0].Active {
		t.Fatal("import lost fields")
	}
	out := filepath.Join(d, "out.json")
	if e = Export(c, out, false); e != nil {
		t.Fatal(e)
	}
	if e = Export(c, out, false); e == nil {
		t.Fatal("overwrite allowed")
	}
	if e = Export(c, out, true); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(out)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	b, _ := os.ReadFile(src)
	if string(b) != raw {
		t.Fatal("source changed")
	}
	os.WriteFile(src, []byte(`{"listen":"a","listen":"b","mappings":[]}`), 0600)
	if _, e = Import(src, d); e == nil {
		t.Fatal("duplicate accepted")
	}
}
func TestLifecycleAndRecovery(t *testing.T) {
	cli := binary(t)
	dir := filepath.Join(t.TempDir(), "data")
	m, e := OpenAt(cli, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Shutdown(true)
	if m.Status().State != NeedsConfig {
		t.Fatal(m.Status())
	}
	if _, e = OpenAt(cli, dir); e == nil {
		t.Fatal("lock not enforced")
	}
	a := config(freePort(t))
	if e = m.Save(a); e != nil {
		t.Fatal(e)
	}
	if m.Status().State != Stopped {
		t.Fatal(m.Status())
	}
	if e = m.Start(); e != nil {
		t.Fatal(e)
	}
	if e = m.Close(); e == nil {
		t.Fatal("close did not require confirmation")
	}
	if m.Status().State != Running {
		t.Fatal(m.Status())
	}
	if e = m.Start(); e == nil {
		t.Fatal("double start")
	}
	if e = m.Stop(false); e == nil {
		t.Fatal("no confirmation")
	}
	resp, e := http.Get("http://" + a.Listen + "/web/")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatal(resp.StatusCode)
	}
	deadline := time.Now().Add(3 * time.Second)
	for m.Status().Total < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	s := m.Status()
	if s.Total != 1 || s.Errors5 != 1 || len(s.Recent) != 1 {
		t.Fatal(s)
	}
	bad := a
	bad.Mappings = nil
	if e = m.Apply(bad, true); e == nil || m.Status().State != Running {
		t.Fatal("invalid apply interrupted process")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	b := config(listener.Addr().String())
	if e = m.Apply(b, false); e == nil || m.Status().State != Running {
		t.Fatal("apply did not require confirmation")
	}
	if e = m.Apply(b, true); e == nil || m.Status().State != Running {
		t.Fatal("failed bind did not recover", e, m.Status())
	}
	next := config(freePort(t))
	if e = m.Apply(next, true); e != nil {
		t.Fatal(e)
	}
	if e = m.Recover(true); e != nil {
		t.Fatal(e)
	}
	if e = m.Stop(true); e != nil {
		t.Fatal(e)
	}
	if m.Status().State != Stopped {
		t.Fatal(m.Status())
	}
	if e = m.Close(); e != nil {
		t.Fatal(e)
	}
	m, e = OpenAt(cli, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Shutdown(true)
	saved, e := m.Saved()
	if e != nil || saved.Listen != a.Listen {
		t.Fatal(e, saved)
	}
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0700 {
		t.Fatal(info.Mode())
	}
	info, _ = os.Stat(filepath.Join(dir, "manifest.json"))
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}
func TestEventsAreBoundedAndSanitized(t *testing.T) {
	m := &Manager{state: Starting}
	p := &child{generation: 1, ready: make(chan struct{})}
	m.process = p
	m.generation = 1
	id := strings.Repeat("a", 32)
	m.event(p, Event{Version: 1, RunID: id, Type: "ready"})
	if m.Status().State != Running {
		t.Fatal(m.Status())
	}
	for i := 0; i < 250; i++ {
		m.event(p, Event{Version: 1, RunID: id, Type: "request", RequestID: id, ServerID: "-", Status: 200, Code: "secret", Duration: 1})
	}
	m.event(p, Event{Version: 1, RunID: id, Type: "snapshot", Total: 300, Dropped: 50})
	s := m.Status()
	if len(s.Recent) != 200 || s.Total != 300 || s.Dropped != 50 || s.Recent[0].Code != "" {
		t.Fatal(s)
	}
	other := &child{generation: 0}
	m.event(other, Event{Version: 1, RunID: id, Type: "snapshot", Total: 999})
	if m.Status().Total != 300 {
		t.Fatal("stale event accepted")
	}
	m.event(p, Event{Version: 1, RunID: id, Type: "request", RequestID: "secret", ServerID: "-", Status: 200})
	b, _ := json.Marshal(m.Status())
	if strings.Contains(string(b), "secret") {
		t.Fatal("secret leaked")
	}
}

func TestVersionTamperingFailsClosed(t *testing.T) {
	m, e := OpenAt(binary(t), filepath.Join(t.TempDir(), "state"))
	if e != nil {
		t.Fatal(e)
	}
	defer m.Shutdown(true)
	if e = m.Save(config(freePort(t))); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(m.dir, m.manifest.Current.File)
	if e = os.WriteFile(p, []byte(`{"mappings":[]}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e = m.Start(); e == nil {
		t.Fatal("modified version accepted")
	}
}
func TestReferenceChangePreventsRecovery(t *testing.T) {
	// Fingerprints are never returned by Status, and changed files fail closed.
	d := t.TempDir()
	key := filepath.Join(d, "key")
	os.WriteFile(key, []byte("secret"), 0600)
	c := config("127.0.0.1:1")
	c.Mappings[0].APIKeyFile = key
	fp, e := fingerprints(c)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(key, []byte("changed"), 0600)
	fp2, e := fingerprints(c)
	if e != nil || fp[key] == fp2[key] {
		t.Fatal("change undetected")
	}
}

func TestRecoveryRefusesChangedReferences(t *testing.T) {
	cli := binary(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	if e := os.WriteFile(key, []byte("first-secret"), 0600); e != nil {
		t.Fatal(e)
	}
	m, e := OpenAt(cli, filepath.Join(dir, "state"))
	if e != nil {
		t.Fatal(e)
	}
	defer m.Shutdown(true)
	a := config(freePort(t))
	a.Mappings[0].Type = "api"
	a.Mappings[0].TargetURL = "https://127.0.0.1:1"
	a.Mappings[0].APIKeyFile = key
	if e = m.Apply(a, false); e != nil {
		t.Fatal(e)
	}
	if e = m.Apply(config(freePort(t)), true); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(key, []byte("second-secret"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = m.Recover(true); e == nil {
		t.Fatal("changed reference accepted")
	}
	if s := m.Status(); s.State != Running || !s.RecoveryError {
		t.Fatal("running child or recovery failure not reported", s)
	}
	b, _ := json.Marshal(m.Status())
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), key) {
		t.Fatal("reference leaked")
	}
}

func TestParentEOF(t *testing.T) {
	if os.Getenv("DESKTOP_EOF_HELPER") == "1" {
		m, e := OpenAt(os.Getenv("DESKTOP_CLI"), os.Getenv("DESKTOP_DIR"))
		if e != nil {
			os.Exit(2)
		}
		if e = m.Apply(config(os.Getenv("DESKTOP_ADDR")), false); e != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString("ready\n")
		os.Exit(0) // Simulate a parent that cannot run cleanup.
	}
	cli := binary(t)
	addr := freePort(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestParentEOF$")
	cmd.Env = append(os.Environ(), "DESKTOP_EOF_HELPER=1", "DESKTOP_CLI="+cli, "DESKTOP_DIR="+filepath.Join(t.TempDir(), "state"), "DESKTOP_ADDR="+addr)
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	line, e := bufio.NewReader(out).ReadString('\n')
	if e != nil || line != "ready\n" {
		t.Fatal(line, e)
	}
	if e = cmd.Wait(); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("child survived parent EOF")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
