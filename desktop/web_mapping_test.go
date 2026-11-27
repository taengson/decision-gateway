package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebHostAndEntrySaveStartRoundTrip(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) }))
	defer up.Close()
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	address := freePort(t)
	c := Config{Listen: address, Mappings: []Mapping{{Prefix: "/portal", Type: "web", TargetURL: up.URL, EntryPath: "/frame_sk.jsp", PublicHost: "portal.localhost"}}}
	if err = m.Save(c); err != nil {
		t.Fatal(err)
	}
	saved, err := m.Saved()
	if err != nil || saved.Mappings[0].EntryPath != c.Mappings[0].EntryPath || saved.Mappings[0].PublicHost != "portal.localhost" {
		t.Fatal(saved, err)
	}
	if err = m.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", "http://"+address+"/frame_sk.jsp", nil)
	req.Host = "portal.localhost:" + strings.Split(address, ":")[1]
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "/frame_sk.jsp" {
		t.Fatal(resp.StatusCode, string(body))
	}
	req, _ = http.NewRequest("GET", "http://"+address+"/__gateway/host-check", nil)
	req.Host = "portal.localhost:" + strings.Split(address, ":")[1]
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Decision-Gateway-Mapping") == "" {
		t.Fatal("host marker missing", resp.StatusCode)
	}
}
