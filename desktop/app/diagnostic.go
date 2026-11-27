package main

import (
	"context"
	"crypto/tls"
	"decision-gateway/internal/netpolicy"
	"decision-gateway/internal/webcheck"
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
	dialer := netpolicy.TargetDialer()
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

// Draft checks intentionally do not read the manager, saved versions or vault.
type MappingCheckRequest struct {
	ID    string         `json:"id"`
	Input webcheck.Input `json:"input"`
}

func (s *Service) CheckMappingDraft(req MappingCheckRequest) (webcheck.Result, error) {
	if len(req.ID) == 0 || len(req.ID) > 80 {
		return webcheck.Result{}, errors.New("검사 식별자가 올바르지 않습니다")
	}
	for _, r := range req.ID {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return webcheck.Result{}, errors.New("검사 식별자가 올바르지 않습니다")
		}
	}
	s.diagMu.Lock()
	if s.diagCancel != nil {
		s.diagMu.Unlock()
		return webcheck.Result{}, errors.New("다른 연결 검사가 진행 중입니다. 완료하거나 취소한 후 다시 시도하세요")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	s.diagCancel = cancel
	s.diagID = req.ID
	s.diagMu.Unlock()
	defer func() {
		cancel()
		s.diagMu.Lock()
		if s.diagID == req.ID {
			s.diagCancel = nil
			s.diagID = ""
		}
		s.diagMu.Unlock()
	}()
	return webcheck.Check(ctx, req.Input), nil
}
func (s *Service) CancelMappingCheck(id string) {
	s.diagMu.Lock()
	defer s.diagMu.Unlock()
	if s.diagID == id && s.diagCancel != nil {
		s.diagCancel()
	}
}
