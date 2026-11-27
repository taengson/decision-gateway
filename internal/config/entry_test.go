package config_test

import (
	"decision-gateway/internal/config"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestEntryPathContract(t *testing.T) {
	for _, p := range []string{"", "/", "/frame_sk.jsp", "/app/Logon.aspx", "/문서.html", "/a%20b.html"} {
		if err := config.ValidateEntryPath(p, "web"); err != nil {
			t.Errorf("valid entry %q: %v", p, err)
		}
	}
	for _, p := range []string{"https://outside.example/", "//outside.example/", "relative", "/a/../b", "/%2e%2e/b", "/%2fadmin", "/a?token=x", "/a#fragment", "/bad\\path"} {
		if config.ValidateEntryPath(p, "web") == nil {
			t.Errorf("invalid entry accepted: %q", p)
		}
	}
	if config.ValidateEntryPath("/index.html", "api") == nil {
		t.Fatal("entry accepted on API")
	}
	base, _ := url.Parse("https://service.example/context")
	entry, err := config.WebEntryURL(base, "/frame_sk.jsp")
	if err != nil || entry.String() != "https://service.example/context/frame_sk.jsp" {
		t.Fatal(entry, err)
	}
}
func TestWebHostValidationAndPersistence(t *testing.T) {
	for _, host := range []string{"jira.localhost", "jira.gateway.example", "Jira.Gateway.Example."} {
		if config.ValidateWebHost(host, "web") != nil {
			t.Fatal(host)
		}
	}
	for _, host := range []string{"http://jira.localhost", "jira.localhost:4040", "localhost", "127.0.0.1", "x..example", "-x.example", "*.example", "x.example/path"} {
		if config.ValidateWebHost(host, "web") == nil {
			t.Fatal("invalid host", host)
		}
	}
	if config.ValidateWebHost("jira.localhost", "api") == nil {
		t.Fatal("API host accepted")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	raw := `{"mappings":[{"prefix":"/portal","type":"web","target_url":"https://service.example","entry_path":"/frame_sk.jsp","public_host":"jira.localhost"}]}`
	os.WriteFile(p, []byte(raw), 0600)
	c, err := config.LoadStructure(p)
	if err != nil || c.Mappings[0].EntryPath != "/frame_sk.jsp" || c.Mappings[0].PublicHost != "jira.localhost" {
		t.Fatal(c, err)
	}
	duplicate := `{"mappings":[{"prefix":"/one","target_url":"https://a.example","public_host":"jira.localhost"},{"prefix":"/two","target_url":"https://b.example","public_host":"JIRA.LOCALHOST"}]}`
	os.WriteFile(p, []byte(duplicate), 0600)
	if _, err = config.LoadStructure(p); err == nil {
		t.Fatal("duplicate service hosts accepted")
	}
}
