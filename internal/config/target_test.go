package config_test

import (
	"decision-gateway/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPSDomainTargets(t *testing.T) {
	for _, raw := range []string{"https://portal.example.com/frame.jsp", "https://mail.example.com/Logon.aspx", "https://wiki.example.com", "https://jira.example.com:8443/base", "http://192.168.20.2:12000"} {
		if _, err := config.ValidateTargetURL(raw, false); err != nil {
			t.Errorf("valid target %s: %v", raw, err)
		}
	}
	for _, raw := range []string{"http://portal.example.com", "https://bad_host.example", "https://999.999.999.999", "https://-bad.example", "https://a..example", "https://user:password@host.example", "https://host.example/path?token=secret", "https://host.example/#fragment", "https://host.example:0", "https://host.example:65536", "https://host.example:", "https://169.254.169.254:443"} {
		if _, err := config.ValidateTargetURL(raw, false); err == nil {
			t.Errorf("unsafe/malformed target accepted: %s", raw)
		}
	}
}
func TestStructureCheckDoesNotResolveVaultValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	ref := strings.Repeat("a", 32)
	raw := `{"mappings":[{"prefix":"/api","type":"api","target_url":"https://api.example.com","api_key_vault_ref":"` + ref + `"}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadStructure(path)
	if err != nil || c.Mappings[0].APIKey != "" {
		t.Fatalf("structure check resolved secret: %v", err)
	}
	if _, err = config.Load(path); err == nil {
		t.Fatal("runtime accepted unresolved vault reference")
	}
	if _, err = config.LoadWithSecrets(path, map[string]string{ref: "sk-test-key"}); err != nil {
		t.Fatal(err)
	}
	raw = strings.ReplaceAll(raw, ref, "not-a-valid-reference")
	os.WriteFile(path, []byte(raw), 0600)
	if _, err = config.LoadStructure(path); err == nil {
		t.Fatal("structure check skipped reference validation")
	}
}
