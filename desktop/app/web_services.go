package main

import (
	"decision-gateway/internal/haproxy"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type WebService struct {
	Name   string `json:"name"`
	Listen string `json:"listen"`
	Target string `json:"target"`
	Mode   string `json:"mode"`
}

func (s *Service) webConfigPath() (string, error) {
	base := s.haConfigDir
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", errors.New("설정 폴더를 찾을 수 없습니다")
		}
		base = filepath.Join(base, "decision-gateway-desktop")
	}
	return filepath.Join(base, "haproxy-web-services.json"), nil
}

func (s *Service) LoadWebServices() ([]WebService, error) {
	path, err := s.webConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []WebService{}, nil
	}
	if err != nil || len(b) > 1048576 {
		return nil, errors.New("웹 서비스 설정을 읽을 수 없습니다")
	}
	var services []WebService
	if json.Unmarshal(b, &services) != nil {
		return nil, errors.New("웹 서비스 설정이 올바르지 않습니다")
	}
	if services == nil {
		services = []WebService{}
	}
	return services, nil
}

func (s *Service) SaveWebServices(services []WebService) error {
	if len(services) > 100 {
		return errors.New("웹 서비스는 최대 100개까지 등록할 수 있습니다")
	}
	items := make([]haproxy.Service, 0, len(services))
	for i, service := range services {
		if len(strings.TrimSpace(service.Name)) == 0 || len(service.Name) > 160 {
			return fmt.Errorf("서비스 %d의 이름을 확인하세요", i+1)
		}
		items = append(items, haproxy.Service{Listen: service.Listen, Target: service.Target, Mode: service.Mode})
	}
	if len(items) > 0 {
		if _, err := haproxy.Generate(items); err != nil {
			return err
		}
	}
	path, err := s.webConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("설정 폴더를 만들 수 없습니다")
	}
	b, err := json.MarshalIndent(services, "", "  ")
	if err != nil {
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".web-config-*")
	if err != nil {
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	if err := f.Close(); err != nil {
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.New("웹 설정을 저장할 수 없습니다")
	}
	return nil
}
