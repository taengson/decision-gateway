package desktop

import (
	"path/filepath"
	"testing"
)

func TestCriteriaSurvivesExportAndImport(t *testing.T) {
	config := NewConfig()
	config.Mappings = []Mapping{{Prefix: "/flash", TargetURL: "http://127.0.0.1:8000", Criteria: "/flash 하위 요청", WebRoot: true}}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Export(config, path, false); err != nil {
		t.Fatal(err)
	}
	got, err := Import(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mappings[0].Criteria != config.Mappings[0].Criteria {
		t.Fatalf("criteria did not survive export and import: %q", got.Mappings[0].Criteria)
	}
	if !got.Mappings[0].WebRoot {
		t.Fatal("root web setting did not survive export and import")
	}
}

func TestKeychainReferenceSurvivesExportAndImport(t *testing.T) {
	config := NewConfig()
	config.Mappings = []Mapping{{Prefix: "/api", TargetURL: "https://127.0.0.1:8443", Type: "api", APIKeyRef: "0123456789abcdef0123456789abcdef"}}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Export(config, path, false); err != nil {
		t.Fatal(err)
	}
	got, err := Import(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mappings[0].APIKeyRef != config.Mappings[0].APIKeyRef {
		t.Fatalf("Keychain reference did not survive export and import: %q", got.Mappings[0].APIKeyRef)
	}
}
