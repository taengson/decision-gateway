package main

import (
	"decision-gateway/internal/haproxy"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type haRun struct {
	cmd      *exec.Cmd
	done     chan struct{}
	dir      string
	listen   string
	target   string
	mode     string
	services []WebService
}

type HAProxyView struct {
	Running  bool         `json:"running"`
	Listen   string       `json:"listen"`
	Target   string       `json:"target"`
	Mode     string       `json:"mode"`
	Error    string       `json:"error"`
	Services []WebService `json:"services"`
}

func (s *Service) HAProxyStatus() HAProxyView {
	s.haMu.Lock()
	defer s.haMu.Unlock()
	view := HAProxyView{Error: s.haError}
	if p := s.haProcess; p != nil {
		view.Running, view.Listen, view.Target, view.Mode = true, p.listen, p.target, p.mode
		view.Services = append([]WebService(nil), p.services...)
	}
	return view
}

// StartHAProxy starts an independently managed test listener. The existing
// Gateway and its stored configuration are not changed.
func (s *Service) StartHAProxy(listen, target, mode string) error {
	return s.startWebServices([]WebService{{Name: "테스트", Listen: listen, Target: target, Mode: mode}})
}

func (s *Service) StartWebServices() error {
	services, err := s.LoadWebServices()
	if err != nil {
		return err
	}
	return s.startWebServices(services)
}

func (s *Service) startWebServices(services []WebService) error {
	s.haMu.Lock()
	defer s.haMu.Unlock()
	if s.haProcess != nil {
		return errors.New("HAProxy가 실행 중입니다. 먼저 중지하세요")
	}
	bin, err := exec.LookPath("haproxy")
	if err != nil {
		return errors.New("HAProxy를 찾을 수 없습니다. 설치 후 앱을 다시 실행하세요")
	}
	dir, err := os.MkdirTemp("", "decision-haproxy-")
	if err != nil {
		return errors.New("임시 설정을 만들 수 없습니다")
	}
	caFile := ""
	needsCA := false
	for _, service := range services {
		if strings.HasPrefix(strings.ToLower(service.Target), "https://") {
			needsCA = true
		}
	}
	if needsCA {
		caFile, err = haproxy.WriteCABundle(dir)
		if err != nil {
			os.RemoveAll(dir)
			return err
		}
	}
	items := make([]haproxy.Service, 0, len(services))
	for _, service := range services {
		items = append(items, haproxy.Service{Listen: service.Listen, Target: service.Target, Mode: service.Mode, CAFile: caFile})
	}
	config, err := haproxy.Generate(items)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	path := filepath.Join(dir, "haproxy.cfg")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		os.RemoveAll(dir)
		return errors.New("임시 설정을 저장할 수 없습니다")
	}
	if output, err := exec.Command(bin, "-c", "-f", path).CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return fmt.Errorf("HAProxy 설정 검사 실패: %s", string(output))
	}
	// Bind once before starting so an existing listener cannot be mistaken for ours.
	for _, service := range services {
		probe, err := net.Listen("tcp", service.Listen)
		if err != nil {
			os.RemoveAll(dir)
			return fmt.Errorf("%s: 수신 주소를 열 수 없습니다. IP와 포트를 확인하세요", service.Name)
		}
		probe.Close()
	}
	p := &haRun{cmd: exec.Command(bin, "-db", "-f", path), done: make(chan struct{}), dir: dir, services: append([]WebService(nil), services...)}
	if len(services) > 0 {
		p.listen, p.target, p.mode = services[0].Listen, services[0].Target, services[0].Mode
	}
	if err := p.cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return errors.New("HAProxy를 시작할 수 없습니다")
	}
	s.haError = ""
	s.haProcess = p
	go func() {
		err := p.cmd.Wait()
		s.haMu.Lock()
		if s.haProcess == p {
			s.haProcess = nil
			s.haError = "HAProxy가 예상하지 못하게 종료됐습니다"
			if err != nil {
				s.haError += ": " + err.Error()
			}
		}
		s.haMu.Unlock()
		os.RemoveAll(p.dir)
		close(p.done)
	}()
	return nil
}

func (s *Service) StopHAProxy() { s.stopHAProxy() }

func (s *Service) stopHAProxy() {
	s.haMu.Lock()
	p := s.haProcess
	if p != nil {
		s.haProcess = nil
		_ = p.cmd.Process.Kill()
	}
	s.haMu.Unlock()
	if p != nil {
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
}
