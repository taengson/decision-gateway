package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type ModelPrerequisites struct {
	RuntimeInstalled bool   `json:"runtime_installed"`
	DockerContext    string `json:"docker_context"`
	DockerReady      bool   `json:"docker_ready"`
	ModelReady       bool   `json:"model_ready"`
	RunningModel     string `json:"running_model"`
}

func supportedModel(model string) bool {
	return model == "vllm-sr/Decision-1.0-Sol-2B" || model == "vllm-sr/Decision-2.0-Kai-0.6B"
}

func (s *Service) ModelPrerequisites(modelName string) ModelPrerequisites {
	var result ModelPrerequisites
	home, _ := os.UserHomeDir()
	if info, err := os.Stat(filepath.Join(home, ".local", "bin", "vllm-sr")); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
		result.RuntimeInstalled = true
	}
	if _, err := exec.LookPath("vllm-sr"); err == nil {
		result.RuntimeInstalled = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "context", "show").Output(); err == nil {
		result.DockerContext = strings.TrimSpace(string(out))
	}
	result.DockerReady = exec.CommandContext(ctx, "docker", "info", "--format", "{{.MemTotal}}").Run() == nil
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get("http://127.0.0.1:8899/v1/systemone/models")
	if err == nil {
		defer resp.Body.Close()
		var payload struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) == nil {
			for _, model := range payload.Models {
				if supportedModel(model.Name) {
					result.RunningModel = model.Name
				}
				if model.Name == modelName {
					result.ModelReady = true
				}
			}
		}
	}
	return result
}

// ModelAvailability checks the local System One endpoint without changing runtime state.
type ModelAvailability struct {
	Reachable bool     `json:"reachable"`
	Models    []string `json:"models"`
}

func (s *Service) ModelAvailability() ModelAvailability {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	return checkModelAvailability(client, "http://127.0.0.1:8899/v1/systemone/models")
}

func checkModelAvailability(client *http.Client, endpoint string) ModelAvailability {
	var result ModelAvailability
	resp, err := client.Get(endpoint)
	if err != nil {
		return result
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result
	}
	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) != nil || payload.Models == nil {
		return result
	}
	result.Reachable = true
	for _, model := range payload.Models {
		result.Models = append(result.Models, model.Name)
	}
	return result
}

type ContainerMemory struct {
	Context string `json:"context"`
	Bytes   int64  `json:"bytes"`
}

type ColimaInfo struct {
	Status     string `json:"status"`
	CPUs       int    `json:"cpus"`
	Memory     int64  `json:"memory"`
	Disk       int64  `json:"disk"`
	HostMemory int64  `json:"host_memory"`
}

func (s *Service) ColimaInfo() (ColimaInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "colima", "list", "--json").Output()
	if err != nil {
		return ColimaInfo{}, errors.New("Colima 설정을 읽을 수 없습니다")
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for decoder.More() {
		var info struct {
			Name string `json:"name"`
			ColimaInfo
		}
		if err := decoder.Decode(&info); err != nil {
			return ColimaInfo{}, errors.New("Colima 설정 응답이 올바르지 않습니다")
		}
		if info.Name == "default" {
			host, err := exec.CommandContext(ctx, "sysctl", "-n", "hw.memsize").Output()
			if err == nil {
				info.HostMemory, _ = strconv.ParseInt(strings.TrimSpace(string(host)), 10, 64)
			}
			return info.ColimaInfo, nil
		}
	}
	return ColimaInfo{}, errors.New("기본 Colima 프로필을 찾지 못했습니다")
}

func (s *Service) ConfigureColima(cpus int, memory int) error {
	if cpus < 1 || cpus > 128 || memory < 1 || memory > 1024 {
		return errors.New("CPU와 메모리 값을 확인하세요")
	}
	info, err := s.ColimaInfo()
	if err != nil {
		return err
	}
	if info.HostMemory <= 0 || int64(memory)*1073741824 >= info.HostMemory {
		return errors.New("Mac 전체 메모리보다 작은 값을 입력하세요")
	}
	return s.modelActionWithArgs("configure-colima", strconv.Itoa(cpus), strconv.Itoa(memory))
}

func (s *Service) ContainerMemory() (ContainerMemory, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	contextBytes, err := exec.CommandContext(ctx, "docker", "context", "show").Output()
	if err != nil {
		return ContainerMemory{}, errors.New("Docker 연결을 확인할 수 없습니다")
	}
	info, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.MemTotal}}").Output()
	if err != nil {
		return ContainerMemory{}, errors.New("Docker 메모리를 확인할 수 없습니다")
	}
	bytes, err := strconv.ParseInt(strings.TrimSpace(string(info)), 10, 64)
	if err != nil || bytes <= 0 {
		return ContainerMemory{}, errors.New("Docker 메모리 응답이 올바르지 않습니다")
	}
	return ContainerMemory{Context: strings.TrimSpace(string(contextBytes)), Bytes: bytes}, nil
}

type ModelStatus struct {
	Action         string     `json:"action"`
	Message        string     `json:"message"`
	Busy           bool       `json:"busy"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	Failed         bool       `json:"failed"`
	Summary        string     `json:"summary"`
	ActivityAt     *time.Time `json:"activity_at,omitempty"`
	CacheBytes     int64      `json:"cache_bytes"`
	CacheChangedAt *time.Time `json:"cache_changed_at,omitempty"`
}

func (s *Service) ModelStatus() ModelStatus {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	status := ModelStatus{Action: s.modelAction, Message: s.modelMessage, Busy: s.modelRunning, Failed: s.modelFailed, Summary: s.modelSummary, CacheBytes: s.modelCacheBytes}
	if !s.modelCacheChangedAt.IsZero() {
		t := s.modelCacheChangedAt
		status.CacheChangedAt = &t
	}
	if !s.modelActivityAt.IsZero() {
		t := s.modelActivityAt
		status.ActivityAt = &t
	}
	if !s.modelStartedAt.IsZero() {
		started := s.modelStartedAt
		status.StartedAt = &started
	}
	return status
}

// ModelAction runs only the bundled project script and fixed actions.
func (s *Service) ModelAction(action string) error {
	if action == "configure-colima" {
		return errors.New("CPU와 메모리를 선택하세요")
	}
	return s.modelActionWithArgs(action)
}

func (s *Service) ModelActionForModel(action, model string) error {
	if !supportedModel(model) || (action != "start" && action != "prepare-start" && action != "delete") {
		return errors.New("지원하지 않는 모델 또는 작업입니다")
	}
	return s.modelActionWithArgs(action, model)
}

func (s *Service) modelActionWithArgs(action string, args ...string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("모델 스크립트는 현재 macOS에서만 지원됩니다")
	}
	if action != "install" && action != "start" && action != "prepare-start" && action != "status" && action != "stop" && action != "delete" && action != "configure-colima" && action != "start-colima" {
		return errors.New("지원하지 않는 작업입니다")
	}
	exe, err := os.Executable()
	if err != nil {
		return errors.New("앱 위치를 찾을 수 없습니다")
	}
	dir := filepath.Dir(exe)
	var script string
	for {
		candidate := filepath.Join(dir, "scripts", "macos", "model.sh")
		if info, e := os.Stat(candidate); e == nil && !info.IsDir() {
			script = candidate
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if script == "" {
		return errors.New("모델 스크립트를 찾지 못했습니다. 프로젝트에서 앱을 빌드해 실행하세요")
	}
	s.modelMu.Lock()
	if s.modelRunning && !(action == "stop" && s.modelAction == "start") {
		s.modelMu.Unlock()
		return errors.New("이전 모델 작업이 진행 중입니다")
	}
	s.modelGeneration++
	generation := s.modelGeneration
	s.modelRunning = true
	s.modelAction = action
	s.modelMessage = ""
	s.modelStartedAt = time.Now()
	s.modelActivityAt = s.modelStartedAt
	s.modelCacheChangedAt = s.modelStartedAt
	s.modelCacheBytes = 0
	s.modelFailed = false
	s.modelSummary = ""
	s.modelMu.Unlock()
	go func() {
		monitorDone := make(chan struct{})
		if action == "start" || action == "prepare-start" {
			model := "vllm-sr/Decision-1.0-Sol-2B"
			if len(args) > 0 {
				model = args[0]
			}
			modelDir := strings.ReplaceAll(model, "/", "--")
			go s.monitorModelFiles(filepath.Join(dir, "models", "runtime-state", "vllm-sr", "engine", modelDir, "models"), generation, monitorDone)
		}
		cmd := exec.Command("/bin/sh", append([]string{script, action}, args...)...)
		home, _ := os.UserHomeDir()
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(home, ".local", "bin")+":"+os.Getenv("PATH"))
		output := &limitedModelOutput{service: s, generation: generation}
		cmd.Stdout, cmd.Stderr = output, output
		err := cmd.Run()
		close(monitorDone)
		s.modelMu.Lock()
		if s.modelGeneration == generation {
			if err != nil {
				s.modelSummary = modelErrorSummary(action, s.modelMessage)
				s.modelMessage = strings.TrimSpace(fmt.Sprintf("%s\n작업 실패: %v", s.modelMessage, err))
				s.modelFailed = true
			}
			if err == nil && s.modelMessage == "" {
				s.modelMessage = "작업이 완료되었습니다."
			}
			s.modelRunning = false
		}
		s.modelMu.Unlock()
	}()
	return nil
}

func (s *Service) monitorModelFiles(root string, generation uint64, done <-chan struct{}) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		var size int64
		_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil || entry == nil {
				return nil
			}
			if entry.Type().IsRegular() {
				if info, e := entry.Info(); e == nil {
					size += info.Size()
				}
			}
			return nil
		})
		s.modelMu.Lock()
		if s.modelGeneration == generation && size != s.modelCacheBytes {
			s.modelCacheBytes = size
			s.modelCacheChangedAt = time.Now()
			s.modelActivityAt = time.Now()
		}
		s.modelMu.Unlock()
	}
}

func modelErrorSummary(action, output string) string {
	lower := strings.ToLower(output)
	if strings.Contains(output, "Colima의 Docker에 연결할 수 없습니다") {
		return "Colima가 중지되었거나 Docker에 연결할 수 없습니다. 아래 Colima 설정에서 시작한 뒤 다시 시도하세요."
	}
	if (action == "start" || action == "prepare-start") && (strings.Contains(lower, "vllm_srun_ready_timeout") || strings.Contains(lower, "did not become ready within")) {
		return "모델이 제한시간 안에 준비되지 않았습니다. 다운로드와 CPU 로딩에 시간이 더 필요할 수 있습니다. 기존 파일을 유지하고 다시 시도하세요."
	}
	if strings.Contains(lower, "another local runtime configuration operation is in progress") {
		return "다른 런타임 작업이 진행 중입니다. 해당 작업이 끝난 뒤 다시 시도하세요."
	}
	return "작업을 완료하지 못했습니다. 아래 실행 내용에서 오류를 확인하세요."
}

type limitedModelOutput struct {
	service    *Service
	generation uint64
}

func (w *limitedModelOutput) Write(p []byte) (int, error) {
	w.service.modelMu.Lock()
	defer w.service.modelMu.Unlock()
	if w.service.modelGeneration == w.generation {
		w.service.modelActivityAt = time.Now()
		w.service.modelMessage += string(p)
		if len(w.service.modelMessage) > 6000 {
			w.service.modelMessage = w.service.modelMessage[len(w.service.modelMessage)-6000:]
		}
	}
	return len(p), nil
}
