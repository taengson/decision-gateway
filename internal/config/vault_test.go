package config_test

import (
	"bytes"
	"decision-gateway/internal/config"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVaultReferencesRequirePrivateSecretResolution(t *testing.T) {
	const ref = "0123456789abcdef0123456789abcdef"
	const secret = "sk-vault-secret-with-no-disk-copy"
	path := filepath.Join(t.TempDir(), "config.json")
	mapping := map[string]any{"prefix": "/api", "target_url": "https://127.0.0.1:8443", "type": "api", "api_key_vault_ref": ref}
	save := func() {
		b, _ := json.Marshal(map[string]any{"mappings": []any{mapping}})
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if _, err := config.Load(path); err == nil {
		t.Fatal("vault resolved without private secrets")
	}
	c, err := config.LoadWithSecrets(path, map[string]string{ref: secret})
	if err != nil {
		t.Fatal(err)
	}
	if c.Mappings[0].APIKey != secret {
		t.Fatal("secret not resolved")
	}
	encoded, _ := json.Marshal(c)
	if bytes.Contains(encoded, []byte(secret)) {
		t.Fatal("secret serialized")
	}
	if _, err = config.LoadWithSecrets(path, map[string]string{ref: "bad\r\nheader"}); err == nil {
		t.Fatal("header injection accepted")
	}
	mapping["api_key_file"] = "not-a-real-file"
	save()
	if _, err = config.LoadWithSecrets(path, map[string]string{ref: secret}); err == nil {
		t.Fatal("multiple secret sources accepted")
	}
	delete(mapping, "api_key_file")
	mapping["type"] = "web"
	save()
	if _, err = config.LoadWithSecrets(path, map[string]string{ref: secret}); err == nil {
		t.Fatal("web secret accepted")
	}
}
