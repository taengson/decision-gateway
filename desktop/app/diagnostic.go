package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"strconv"
	"time"
)

type Diagnostic struct {
	Result    string    `json:"result"`
	CheckedAt time.Time `json:"checked_at"`
}

// Diagnose only accepts an index in the saved configuration, never a URL.
func (s *Service) Diagnose(index int) (Diagnostic, error) {
	s.diagMu.Lock()
	if s.diagCancel != nil {
		s.diagMu.Unlock()
		return Diagnostic{}, errors.New("diagnostic already running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	s.diagCancel = cancel
	s.diagMu.Unlock()
	defer func() { cancel(); s.diagMu.Lock(); s.diagCancel = nil; s.diagMu.Unlock() }()
	c, err := s.manager.DiagnosticConfig()
	if err != nil {
		return Diagnostic{}, err
	}
	if index < 0 || index >= len(c.Mappings) {
		return Diagnostic{}, errors.New("saved mapping unavailable")
	}
	return probe(ctx, c.Mappings[index].TargetURL), nil
}

func (s *Service) CancelDiagnostic() {
	s.diagMu.Lock()
	defer s.diagMu.Unlock()
	if s.diagCancel != nil {
		s.diagCancel()
	}
}

func probe(ctx context.Context, target string) Diagnostic {
	result := Diagnostic{Result: "failed", CheckedAt: time.Now()}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return result
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if n, e := strconv.Atoi(port); e != nil || n < 1 || n > 65535 {
		return result
	}
	dialer := &net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err == nil {
		defer conn.Close()
		if u.Scheme == "https" {
			t := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
			err = t.HandshakeContext(ctx)
			if err == nil {
				result.Result = "tls_ok"
			}
		} else {
			result.Result = "tcp_ok"
		}
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			result.Result = "cancelled"
		} else {
			result.Result = "timeout"
		}
	}
	return result
}
