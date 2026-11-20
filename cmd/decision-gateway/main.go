package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/relay"
)

func main() {
	path := flag.String("config", "", "path to JSON configuration")
	check := flag.Bool("check", false, "validate configuration without listening")
	flag.Parse()
	if *path == "" {
		fmt.Fprintln(os.Stderr, "-config is required")
		os.Exit(2)
	}
	c, err := config.Load(*path)
	if err != nil {
		log.Printf("invalid configuration: %v", err)
		os.Exit(1)
	}
	if *check {
		fmt.Println("configuration valid")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := &http.Server{Addr: c.Listen, Handler: relay.New(c), ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10}
	if c.Private != nil {
		s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*c.Private.Certificate}}
	}
	log.Printf("starting gateway listener")
	if err := serve(ctx, s, c.Private != nil); err != nil {
		log.Printf("server stopped: %v", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, s *http.Server, useTLS bool) error {
	listener, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	return serveListener(ctx, s, listener, useTLS)
}

func serveListener(ctx context.Context, s *http.Server, listener net.Listener, useTLS bool) error {
	return serveListenerTimeout(ctx, s, listener, useTLS, 10*time.Second)
}

func serveListenerTimeout(ctx context.Context, s *http.Server, listener net.Listener, useTLS bool, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		if useTLS {
			done <- s.ServeTLS(listener, "", "")
		} else {
			done <- s.Serve(listener)
		}
	}()
	select {
	case err := <-done:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := s.Shutdown(shutdown); err != nil {
			_ = s.Close()
			<-done
			return err
		}
		if err := <-done; err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}
