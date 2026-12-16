package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/events"
	"decision-gateway/internal/relay"
)

type parentControl struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Prefix  string `json:"prefix,omitempty"`
	Service string `json:"service,omitempty"`
	Alias   string `json:"alias,omitempty"`
}

func main() {
	path := flag.String("config", "", "path to JSON configuration")
	check := flag.Bool("check", false, "validate configuration without listening")
	structureOnly := flag.Bool("check-structure", false, "check configuration without resolving API key values (requires -check)")
	eventMode := flag.Bool("events-json", false, "emit management events as JSON lines")
	eventVersion := flag.Int("events-version", 1, "management event version (1 or 2)")
	parentStdin := flag.Bool("parent-stdin", false, "stop when parent stdin closes")
	secretsFD := flag.Int("secrets-fd", 0, "private desktop secret pipe (fd 3)")
	secretsStdin := flag.Bool("secrets-stdin", false, "private desktop secret frame on stdin")
	flag.Parse()
	var reporter *events.Reporter
	if *eventMode {
		reporter = events.NewVersion(os.Stdout, *eventVersion)
		if reporter == nil {
			fmt.Fprintln(os.Stderr, "event initialization failed")
			os.Exit(1)
		}
	}
	if *path == "" {
		if reporter != nil {
			reporter.Lifecycle("check", "config_required")
			reporter.Flush()
		}
		fmt.Fprintln(os.Stderr, "-config is required")
		os.Exit(2)
	}
	var secrets map[string]string
	var parentReader io.Reader = os.Stdin
	if *secretsStdin {
		if *secretsFD != 0 {
			fmt.Fprintln(os.Stderr, "invalid secret pipe")
			os.Exit(1)
		}
		reader := bufio.NewReaderSize(os.Stdin, 1024*1024+1)
		frame, err := reader.ReadSlice('\n')
		if err != nil || len(frame) > 1024*1024 || json.Unmarshal(frame, &secrets) != nil {
			fmt.Fprintln(os.Stderr, "invalid secret pipe")
			os.Exit(1)
		}
		clear(frame)
		parentReader = reader
	}
	if *secretsFD != 0 {
		if *secretsFD != 3 {
			fmt.Fprintln(os.Stderr, "invalid secret pipe")
			os.Exit(1)
		}
		f := os.NewFile(3, "desktop-secrets")
		if f == nil {
			os.Exit(1)
		}
		d := json.NewDecoder(io.LimitReader(f, 1024*1024+1))
		err := d.Decode(&secrets)
		if err != nil || d.Decode(new(any)) != io.EOF {
			f.Close()
			fmt.Fprintln(os.Stderr, "invalid secret pipe")
			os.Exit(1)
		}
		f.Close()
	}
	if *structureOnly && (!*check || *secretsFD != 0 || *secretsStdin) {
		fmt.Fprintln(os.Stderr, "-check-structure requires -check and no secret pipe")
		os.Exit(2)
	}
	var c *config.Config
	var err error
	if *structureOnly {
		c, err = config.LoadStructure(*path)
	} else {
		c, err = config.LoadWithSecrets(*path, secrets)
	}
	clear(secrets)
	if err != nil {
		if reporter != nil {
			code := "invalid_configuration"
			switch err.Error() {
			case "invalid or unauthorized listen address":
				code = "invalid_listen"
			case "invalid or unauthorized target", "invalid target URL", "invalid target host", "invalid target port", "invalid target base path":
				code = "invalid_target"
			case "invalid vault API key", "invalid Keychain API key", "invalid Keychain API key reference", "invalid API key file", "multiple API key sources", "API key requires an HTTPS API mapping":
				code = "invalid_api_key"
			case "overlapping prefixes":
				code = "overlapping_prefixes"
			case "at least one mapping is required":
				code = "mapping_required"
			}
			reporter.Lifecycle("check", code)
			reporter.Flush()
		}
		log.Printf("invalid configuration: %v", err)
		os.Exit(1)
	}
	if *check {
		if reporter != nil {
			reporter.Lifecycle("check", "valid")
			reporter.Flush()
		} else {
			fmt.Println("configuration valid")
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	gateway := relay.New(c)
	if reporter != nil {
		gateway.Observe(reporter)
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-reporter.Failed():
					stop()
					return
				case <-ticker.C:
					reporter.Snapshot()
				}
			}
		}()
	}
	if *parentStdin {
		go func() {
			defer stop()
			if reporter == nil {
				_, _ = io.Copy(io.Discard, parentReader)
				return
			}
			scanner := bufio.NewScanner(parentReader)
			scanner.Buffer(make([]byte, 1024), 8192)
			for scanner.Scan() {
				var request parentControl
				if json.Unmarshal(scanner.Bytes(), &request) != nil || len(request.ID) == 0 || len(request.ID) > 64 || len(request.Prefix) > 256 || len(request.Service) > 256 || len(request.Alias) > 256 {
					continue
				}
				kind, prefix, controlErr := "control_error", request.Prefix, "unknown command"
				var assignments []events.PoolAssignment
				var loads []events.CandidateLoad
				switch request.Type {
				case "pool_assignments":
					kind, controlErr = "pool_assignments", ""
					for _, a := range gateway.PoolAssignments() {
						if request.Prefix == "" || a.Pool == request.Prefix {
							assignments = append(assignments, events.PoolAssignment{Pool: a.Pool, ClientIP: a.ClientIP, Service: a.Service, Alias: a.Alias, Active: a.Active, ExpiresAt: a.ExpiresAt, ResetPending: a.ResetPending, Fallback: a.Fallback})
						}
					}
				case "reset_pool_assignments":
					kind = "pool_reset"
					if request.Prefix == "" || !gateway.ResetPoolAssignments(request.Prefix) {
						controlErr = "pool not found"
					} else {
						controlErr = ""
					}
				case "pool_loads":
					kind = "pool_loads"
					values, err := gateway.PoolLoads(prefix)
					if err != nil {
						controlErr = "pool not found"
					} else {
						controlErr = ""
						for _, v := range values {
							loads = append(loads, events.CandidateLoad{Service: v.Service, Alias: v.Alias, Available: v.Available, Status: v.Status, Running: v.Running, Waiting: v.Waiting})
						}
					}
				case "candidate_load":
					kind, controlErr = "candidate_load", ""
					v := gateway.CandidateLoad(request.Service, request.Alias)
					loads = append(loads, events.CandidateLoad{Service: v.Service, Alias: v.Alias, Available: v.Available, Status: v.Status, Running: v.Running, Waiting: v.Waiting})
				}
				if !reporter.ControlReplyWithLoads(request.ID, kind, prefix, assignments, loads, controlErr) {
					return
				}
			}
		}()
	}
	s := &http.Server{Addr: c.Listen, Handler: gateway, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10}
	if c.Private != nil {
		s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*c.Private.Certificate}}
	}
	log.Printf("starting gateway listener")
	listener, err := net.Listen("tcp", s.Addr)
	if err != nil {
		if reporter != nil {
			code := "listen_failed"
			if isAddressInUse(err) {
				code = "listen_in_use"
			} else if isAddressUnavailable(err) {
				code = "listen_address_unavailable"
			}
			reporter.Lifecycle("failed", code)
			reporter.Flush()
		}
		log.Printf("server stopped: %v", err)
		os.Exit(1)
	}
	listeners := []net.Listener{listener}
	listenHost, _, _ := net.SplitHostPort(c.Listen)
	for _, mapping := range c.Mappings {
		if mapping.LANWebPort == 0 || (mapping.Active != nil && !*mapping.Active) {
			continue
		}
		l, listenErr := net.Listen("tcp", net.JoinHostPort(listenHost, strconv.Itoa(mapping.LANWebPort)))
		if listenErr != nil {
			for _, opened := range listeners {
				_ = opened.Close()
			}
			if reporter != nil {
				code := "listen_failed"
				if isAddressInUse(listenErr) {
					code = "listen_in_use"
				}
				reporter.Lifecycle("failed", code)
				reporter.Flush()
			}
			log.Printf("service listener port %d failed: %v", mapping.LANWebPort, listenErr)
			os.Exit(1)
		}
		if mapping.HTTPS != nil {
			l = serviceTLSListener(l, mapping.HTTPS)
		}
		listeners = append(listeners, l)
	}
	if reporter != nil {
		reporter.Lifecycle("ready", "")
	}
	if err := serveListeners(ctx, s, listeners, c.Private != nil); err != nil {
		if reporter != nil {
			reporter.Lifecycle("failed", "server_failed")
			reporter.Flush()
		}
		log.Printf("server stopped: %v", err)
		os.Exit(1)
	}
	if reporter != nil {
		reporter.Lifecycle("stopped", "")
		reporter.Flush()
	}
}

func serviceTLSListener(l net.Listener, certificate *config.ServiceTLS) net.Listener {
	return tls.NewListener(l, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*certificate.Certificate}, NextProtos: []string{"http/1.1"}})
}

func serveListeners(ctx context.Context, s *http.Server, listeners []net.Listener, useTLS bool) error {
	if len(listeners) == 1 {
		return serveListener(ctx, s, listeners[0], useTLS)
	}
	done := make(chan error, len(listeners))
	for _, listener := range listeners {
		go func(l net.Listener) {
			if useTLS {
				done <- s.ServeTLS(l, "", "")
			} else {
				done <- s.Serve(l)
			}
		}(listener)
	}
	var cause error
	select {
	case cause = <-done:
		if errors.Is(cause, http.ErrServerClosed) {
			cause = nil
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Shutdown(shutdown); err != nil {
		_ = s.Close()
		if cause == nil {
			cause = err
		}
	}
	return cause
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
