package config_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"decision-gateway/internal/config"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPrivateConfig(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	base := map[string]any{"listen": "192.0.2.10:8443", "private": map[string]any{"public_origin": "https://127.0.0.1:8443", "cert_file": certPath, "key_file": keyPath, "client_cidrs": []string{"192.0.2.0/24"}}, "mappings": []any{map[string]any{"prefix": "/x", "target_url": "https://198.51.100.1:443"}}}
	load := func(c map[string]any) error {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "config.json")
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		_, err = config.Load(path)
		return err
	}
	if err := load(base); err != nil {
		t.Fatalf("valid configuration: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"wildcard listener", func(c map[string]any) { c["listen"] = "0.0.0.0:8443" }},
		{"remote plaintext", func(c map[string]any) {
			c["mappings"].([]any)[0].(map[string]any)["target_url"] = "http://198.51.100.1:443"
		}},
		{"HTTP DNS target", func(c map[string]any) {
			c["mappings"].([]any)[0].(map[string]any)["target_url"] = "http://example.com:443"
		}},
		{"missing CIDR", func(c map[string]any) { c["private"].(map[string]any)["client_cidrs"] = []string{} }},
		{"wrong certificate name", func(c map[string]any) { c["private"].(map[string]any)["public_origin"] = "https://example.com:8443" }},
		{"missing key", func(c map[string]any) { c["private"].(map[string]any)["key_file"] = "missing" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(base)
			var c map[string]any
			if err := json.Unmarshal(b, &c); err != nil {
				t.Fatal(err)
			}
			tc.change(c)
			if err := load(c); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}

func TestInvalidConfigs(t *testing.T) {
	for _, s := range []string{
		`{"mappings":[{"prefix":"/a","target_url":"http://127.0.0.1/"},{"prefix":"/a/b","target_url":"http://127.0.0.1/"}]}`,
		`{"mappings":[{"prefix":"/a","target_url":"http://127.0.0.1/"},{"prefix":"/a","target_url":"http://127.0.0.1/"}]}`,
		`{"mappings":[],"mappings":[]}`,
		`{"mappings":[],"unknown":1}`,
		`{"mappings":[]} {}`,
		`{"mappings":[{"prefix":"/a","target_url":"http://example.com/"}]}`,
		`{"mappings":[{"prefix":"/a","target_url":"http://127.0.0.1/a/../b"}]}`,
		`{"mappings":[{"prefix":"/api","target_url":"http://127.0.0.1","type":"api","web_root":true}]}`,
		`{"mappings":[{"prefix":"/a","target_url":"http://127.0.0.1","web_root":true},{"prefix":"/b","target_url":"http://127.0.0.1","web_root":true}]}`,
	} {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(p); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestAPIKeyValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	key := filepath.Join(dir, "key")
	for _, tc := range []struct {
		name, value, target, typ string
		mode                     os.FileMode
		valid                    bool
	}{
		{"valid", "abc-123\n", "https://127.0.0.1:443", "api", 0600, true},
		{"punctuation", "abc:key=more!", "https://127.0.0.1:443", "api", 0600, true},
		{"empty", "", "https://127.0.0.1:443", "api", 0600, false},
		{"newline", "a\nb", "https://127.0.0.1:443", "api", 0600, false},
		{"permissions", "abc", "https://127.0.0.1:443", "api", 0644, false},
		{"plaintext", "abc", "http://127.0.0.1:80", "api", 0600, false},
		{"web", "abc", "https://127.0.0.1:443", "web", 0600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// POSIX permission bits do not exist on Windows.
			if tc.name == "permissions" && runtime.GOOS == "windows" {
				t.Skip("POSIX file modes unavailable on Windows")
			}
			if err := os.WriteFile(key, []byte(tc.value), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(key, tc.mode); err != nil {
				t.Fatal(err)
			}
			data := fmt.Sprintf(`{"mappings":[{"prefix":"/api","target_url":%q,"type":%q,"api_key_file":"key"}]}`, tc.target, tc.typ)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := config.Load(path)
			valid := tc.valid && runtime.GOOS != "windows"
			if (err == nil) != valid {
				t.Fatalf("load: %v", err)
			}
		})
	}
}

func TestPrivateNetworkHTTPMapping(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows key files fail closed until ACL checks are implemented")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	value := `{"listen":"127.0.0.1:8080","mappings":[{"prefix":"/h100","target_url":"http://172.16.10.30:12000/v1","type":"api","api_key_file":"key"}]}`
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mappings[0].APIKey != "test-key" || c.Mappings[0].Target.Host != "172.16.10.30:12000" {
		t.Fatal("API key or target was not loaded")
	}
}

func TestDecisionSettingsValidation(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{"default", `{"decision":{"enabled":true},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, true},
		{"kai", `{"decision":{"enabled":true,"model":"vllm-sr/Decision-2.0-Kai-0.6B","timeout_seconds":20},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, true},
		{"vela2", `{"decision":{"enabled":true,"model":"vllm-sr/Vela-2.0-0.8B"},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, true},
		{"removed vela3", `{"decision":{"enabled":true,"model":"vllm-sr/vela3-lite"},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, false},
		{"removed sol", `{"decision":{"enabled":true,"model":"vllm-sr/Decision-1.0-Sol-2B"},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, false},
		{"unsupported", `{"decision":{"enabled":true,"model":"other"},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, false},
		{"timeout", `{"decision":{"enabled":true,"model":"vllm-sr/Decision-2.0-Kai-0.6B","timeout_seconds":121},"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`, false},
		{"reserved", `{"decision":{"enabled":true,"model":"vllm-sr/Decision-2.0-Kai-0.6B"},"mappings":[{"prefix":"/__gateway/find","target_url":"http://127.0.0.1:8081"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			loaded, err := config.Load(path)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
			if tc.name == "default" && loaded.Decision.Model != config.DefaultDecisionModel {
				t.Fatalf("default model: %s", loaded.Decision.Model)
			}
		})
	}
}

func TestDefaultListenPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:8081"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:4040" {
		t.Fatalf("default listen: %s", c.Listen)
	}
}
