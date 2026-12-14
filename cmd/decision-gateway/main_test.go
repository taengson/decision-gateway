package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestGracefulShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverDone := make(chan error, 1)
	go func() { serverDone <- serveListener(ctx, s, listener, false) }()
	clientDone := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			resp.Body.Close()
		}
		clientDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	select {
	case err := <-serverDone:
		t.Fatalf("server exited before request completed: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-clientDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not finish")
	}
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestGatewayProcessHelper(t *testing.T) {
	if os.Getenv("GATEWAY_TEST_HELPER") != "1" {
		return
	}
	flag.CommandLine = flag.NewFlagSet("gateway", flag.ExitOnError)
	os.Args = []string{"gateway", "-config", os.Getenv("GATEWAY_TEST_CONFIG")}
	if os.Getenv("GATEWAY_TEST_CHECK") == "1" {
		os.Args = append(os.Args, "-check")
	}
	main()
	os.Exit(0)
}

func TestProcessConfigurationReplacementAndRecovery(t *testing.T) {
	// The helper gateway is stopped with SIGTERM, which Windows does not provide.
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM-based process lifecycle is Unix-only")
	}
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "A") }))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "B") }))
	defer b.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	path := filepath.Join(t.TempDir(), "gateway.json")
	write := func(target string) {
		t.Helper()
		data := fmt.Sprintf(`{"listen":%q,"mappings":[{"prefix":"/api","target_url":%q,"type":"api"}]}`, address, target)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	command := func(check bool) *exec.Cmd {
		c := exec.Command(os.Args[0], "-test.run=^TestGatewayProcessHelper$")
		c.Env = append(os.Environ(), "GATEWAY_TEST_HELPER=1", "GATEWAY_TEST_CONFIG="+path)
		if check {
			c.Env = append(c.Env, "GATEWAY_TEST_CHECK=1")
		}
		return c
	}
	run := func(target, want string) {
		t.Helper()
		write(target)
		if out, err := command(true).CombinedOutput(); err != nil {
			t.Fatalf("check: %v: %s", err, out)
		}
		cmd := command(false)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wait := make(chan error, 1)
		go func() { wait <- cmd.Wait() }()
		stopped := false
		defer func() {
			if !stopped {
				_ = cmd.Process.Kill()
				<-wait
			}
		}()
		client := &http.Client{Timeout: time.Second}
		deadline := time.After(5 * time.Second)
		for {
			resp, err := client.Get("http://" + address + "/api")
			if err == nil {
				body, e := io.ReadAll(resp.Body)
				resp.Body.Close()
				if e != nil || resp.StatusCode != 200 || string(body) != want {
					t.Fatalf("response %d %q: %v", resp.StatusCode, body, e)
				}
				break
			}
			select {
			case err := <-wait:
				stopped = true
				t.Fatalf("gateway exited: %v", err)
			case <-deadline:
				t.Fatal("gateway did not start")
			case <-time.After(10 * time.Millisecond):
			}
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-wait:
			stopped = true
			if err != nil {
				t.Fatalf("gateway exit: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("gateway did not stop")
		}
	}
	run(a.URL, "A")
	write("http://example.com:80")
	if err := command(true).Run(); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	run(b.URL, "B")
	run(a.URL, "A")
}

func TestShutdownForcesActiveConnections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	finished := make(chan struct{})
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(finished)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveListenerTimeout(ctx, s, listener, false, 50*time.Millisecond) }()
	clientDone := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if resp != nil {
			resp.Body.Close()
		}
		clientDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("handler context was not cancelled")
	}
	select {
	case err := <-clientDone:
		if err == nil {
			t.Fatal("client connection not closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client not released")
	}
}
