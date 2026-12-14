package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLANHTTPCLIForward(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "gateway-ok") }))
	defer upstream.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	dir := t.TempDir()
	binName := "gateway"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	build := exec.Command("go", "build", "-o", bin, ".")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	path := filepath.Join(dir, "config.json")
	conf := fmt.Sprintf(`{"listen":%q,"lan_http":true,"mappings":[{"prefix":"/api","type":"api","target_url":%q}]}`, addr, upstream.URL)
	os.WriteFile(path, []byte(conf), 0600)
	cmd := exec.Command(bin, "-config", path)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	client := http.Client{Timeout: time.Second}
	var response *http.Response
	for i := 0; i < 50; i++ {
		response, err = client.Get("http://" + addr + "/api/test")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != 200 || string(body) != "gateway-ok" {
		t.Fatal(response.Status, string(body))
	}
}
