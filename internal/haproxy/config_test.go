package haproxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateRejectsUnsafeInputs(t *testing.T) {
	valid := Service{Listen: "127.0.0.1:18081", Target: "192.168.20.242:12200", Mode: "http"}
	cases := [][]Service{
		nil,
		{{Listen: "0.0.0.0:18081", Target: valid.Target, Mode: "http"}},
		{{Listen: "127.0.0.1:18081\n    bind *:80", Target: valid.Target, Mode: "http"}},
		{{Listen: valid.Listen, Target: "example.com:80", Mode: "http"}},
		{{Listen: valid.Listen, Target: "https://user:secret@example.com/", Mode: "http"}},
		{{Listen: valid.Listen, Target: "https://example.com/path", Mode: "tcp"}},
		{{Listen: valid.Listen, Target: valid.Listen, Mode: "http"}},
		{{Listen: valid.Listen, Target: valid.Target, Mode: "http\n    bind *:80"}},
		{valid, valid},
	}
	for _, services := range cases {
		if _, err := Generate(services); err == nil {
			t.Errorf("accepted invalid services: %#v", services)
		}
	}
}

func TestHTTPSURLConfig(t *testing.T) {
	config, err := Generate([]Service{{Listen: "127.0.0.1:18081", Target: "https://localhost/Mail/Default.aspx", Mode: "http"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"set-header Host localhost", "localhost:443 ssl verify required", "sni str(localhost) verifyhost localhost"} {
		if !strings.Contains(config, want) {
			t.Errorf("missing %q in generated config", want)
		}
	}
	bin, err := exec.LookPath("haproxy")
	if err != nil {
		t.Skip("HAProxy not installed")
	}
	path := filepath.Join(t.TempDir(), "haproxy.cfg")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(bin, "-c", "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("invalid HTTPS configuration: %v\n%s", err, output)
	}
}

func TestGenerateHAProxyConfig(t *testing.T) {
	config, err := Generate([]Service{
		{Listen: "127.0.0.1:18081", Target: "192.168.20.242:12200", Mode: "http"},
		{Listen: "[::1]:18082", Target: "[::1]:443", Mode: "tcp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config, "timeout server 30m") {
		t.Fatal("missing idle timeout")
	}
	bin, err := exec.LookPath("haproxy")
	if err != nil {
		t.Skip("HAProxy not installed")
	}
	path := filepath.Join(t.TempDir(), "haproxy.cfg")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(bin, "-c", "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("invalid configuration: %v\n%s", err, output)
	}
}
