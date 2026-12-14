package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func windowsGatewayBinary(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "decision-gateway.exe")
	cmd := exec.Command("go", "build", "-o", p, "./cmd/decision-gateway")
	cmd.Dir = ".."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}
	return p
}

func TestWindowsBasicGatewayLifecycle(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
	}))
	defer upstream.Close()
	cli, dir := windowsGatewayBinary(t), t.TempDir()
	m, err := OpenAt(cli, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if other, err := OpenAt(cli, dir); err == nil {
		other.Close()
		t.Fatal("second manager acquired lock")
	}
	c := Config{Listen: freePort(t), Mappings: []Mapping{
		{Prefix: "/web", Type: "web", TargetURL: upstream.URL},
		{Prefix: "/api", Type: "api", TargetURL: upstream.URL},
	}}
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, auth, want string }{
		{"GET", "/web/example", "", "GET /example "},
		{"POST", "/api/example", "Bearer client-key", "POST /example "},
	} {
		req, err := http.NewRequest(tc.method, "http://"+c.Listen+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || string(body) != tc.want {
			t.Fatalf("%s: %d %q", tc.path, res.StatusCode, body)
		}
	}
	if err := m.Stop(true); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(true); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	m2, err := OpenAt(cli, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Shutdown(true)
	if saved, err := m2.Saved(); err != nil || len(saved.Mappings) != 2 {
		t.Fatalf("saved config: %+v, %v", saved, err)
	}
}

func TestWindowsVaultSecretPipe(t *testing.T) {
	m, err := OpenAt(windowsGatewayBinary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if err := m.CreateVault("test-password"); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey("test-api-key")
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Listen: freePort(t), Mappings: []Mapping{{Prefix: "/api", Type: "api", TargetURL: "https://127.0.0.1:1", APIKeyVaultRef: ref}}}
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m.ViewState().SavedVersion, "test-api-key") {
		t.Fatal("secret in status")
	}
}
