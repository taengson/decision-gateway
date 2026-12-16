package main

import (
	"embed"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"decision-gateway/desktop"
	gatewayevents "decision-gateway/internal/events"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

type Service struct {
	manager             *desktop.Manager
	diagMu              sync.Mutex
	diagCancel          func()
	diagID              string
	modelMu             sync.Mutex
	modelAction         string
	modelMessage        string
	modelRunning        bool
	modelGeneration     uint64
	modelStartedAt      time.Time
	modelFailed         bool
	modelSummary        string
	modelActivityAt     time.Time
	modelCacheChangedAt time.Time
	modelCacheBytes     int64
	// runtimeMu guards the container runtime pinned for this app session.
	// The selection lives only as long as the Service instance: there is no
	// global state and nothing is persisted across restarts.
	runtimeMu     sync.Mutex
	runtimeSel    runtimeSelection
	runtimePinned bool
}

func (s *Service) NewConfig() desktop.Config                { return desktop.NewConfig() }
func (s *Service) StoreAPIKey(value string) (string, error) { return s.manager.StoreVaultKey(value) }
func (s *Service) SaveVaultAPIKey(c desktop.Config, index int, value string) (desktop.Config, error) {
	return s.manager.SaveVaultAPIKey(c, index, value)
}
func (s *Service) RevealAPIKey(ref, password string) (string, error) {
	return s.manager.RevealVaultKey(ref, password)
}
func (s *Service) VaultState() (desktop.VaultState, error) { return s.manager.VaultState() }
func (s *Service) CreateVault(password string) error       { return s.manager.CreateVault(password) }
func (s *Service) UnlockVault(password string) error       { return s.manager.UnlockVault(password) }
func (s *Service) LockVault()                              { s.manager.LockVault() }
func (s *Service) ChangeVaultPassword(current, password string) error {
	return s.manager.ChangeVaultPassword(current, password)
}
func (s *Service) ResetVault(confirmation string) (desktop.Config, error) {
	return s.manager.ResetVault(confirmation)
}
func (s *Service) Saved() (desktop.Config, error) { return s.manager.Saved() }
func (s *Service) Status() desktop.Status         { return s.manager.Status() }
func (s *Service) ViewState() desktop.ViewState   { return s.manager.ViewState() }
func (s *Service) PoolAssignments(prefix string) ([]desktop.PoolAssignment, error) {
	return s.manager.PoolAssignments(prefix)
}
func (s *Service) ResetPoolAssignments(prefix string) error {
	return s.manager.ResetPoolAssignments(prefix)
}
func (s *Service) PoolLoads(prefix string) ([]gatewayevents.CandidateLoad, error) {
	return s.manager.PoolLoads(prefix)
}
func (s *Service) CandidateLoad(service, alias string) (gatewayevents.CandidateLoad, error) {
	return s.manager.CandidateLoad(service, alias)
}

// OpenHistoryFolder opens only the configured local log directory.
func (s *Service) OpenHistoryFolder() error {
	status := s.manager.HistoryStatus()
	if !status.Enabled || status.Path == "" {
		return errors.New("로그 저장 폴더를 사용할 수 없습니다")
	}
	var command string
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "linux":
		command = "xdg-open"
	default:
		return errors.New("이 운영체제에서는 폴더 열기를 지원하지 않습니다")
	}
	cmd := exec.Command(command, status.Path)
	if err := cmd.Start(); err != nil {
		return errors.New("로그 폴더를 열지 못했습니다")
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
func (s *Service) HistoryStatus() desktop.HistoryStatus { return s.manager.HistoryStatus() }
func (s *Service) MonitoringHistory(q desktop.HistoryQuery) (desktop.HistoryResult, error) {
	return s.manager.MonitoringHistory(q)
}
func (s *Service) UsageHistory(q desktop.HistoryQuery) (desktop.UsageResult, error) {
	return s.manager.UsageHistory(q)
}
func (s *Service) HistoryHour(t time.Time, offset int) (desktop.HistoryPage, error) {
	return s.manager.HistoryHour(t, offset)
}
func (s *Service) MappingIssues(c desktop.Config) []desktop.MappingIssue {
	return desktop.MappingIssues(c)
}
func (s *Service) StoredRequestMonitoring(q desktop.MonitorQuery) (desktop.MonitorView, error) {
	return s.manager.StoredRequestMonitoring(q)
}
func (s *Service) RequestMonitoring(q desktop.MonitorQuery) desktop.MonitorView {
	return s.manager.RequestMonitoring(q)
}
func (s *Service) Import(path, tlsDir string) (desktop.Config, error) {
	return desktop.Import(path, tlsDir)
}
func (s *Service) Export(c desktop.Config, path string, overwrite bool) error {
	return desktop.Export(c, path, overwrite)
}
func (s *Service) PrepareServiceHTTPS(c desktop.Config, index int) (*desktop.ServiceTLS, error) {
	return s.manager.PrepareServiceHTTPS(c, index)
}
func (s *Service) Check(c desktop.Config) error                 { return s.manager.Check(c) }
func (s *Service) Save(c desktop.Config) error                  { return s.manager.Save(c) }
func (s *Service) Apply(c desktop.Config, confirmed bool) error { return s.manager.Apply(c, confirmed) }
func (s *Service) Start() error                                 { return s.manager.Start() }
func (s *Service) Restart(confirmed bool) error                 { return s.manager.Restart(confirmed) }
func (s *Service) Stop(confirmed bool) error                    { return s.manager.Stop(confirmed) }
func (s *Service) Recover(confirmed bool) error                 { return s.manager.Recover(confirmed) }

func main() {
	home, _ := os.UserHomeDir()
	if err := os.Setenv("PATH", toolSearchPath(runtime.GOOS, os.Getenv("PATH"), home)); err != nil {
		log.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	// The build must place the matching CLI next to the application executable.
	cliName := "decision-gateway"
	if runtime.GOOS == "windows" {
		cliName += ".exe"
	}
	manager, err := desktop.Open(filepath.Join(filepath.Dir(exe), cliName))
	if err != nil {
		log.Fatal(err)
	}
	defer manager.Shutdown(true)
	root := filepath.Dir(exe)
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			root = ""
			break
		}
		root = parent
	}
	if root != "" {
		_ = manager.EnableHistory(filepath.Join(root, "logs"))
	}

	content, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	var app *application.App
	var asking atomic.Bool
	requestQuit := func() bool {
		if manager.Shutdown(false) == nil {
			return true
		}
		if asking.CompareAndSwap(false, true) {
			d := app.Dialog.Question().SetTitle("앱 종료").SetMessage("게이트웨이를 중지하고 앱을 종료합니까?")
			yes := d.AddButton("중지 후 종료")
			no := d.AddButton("취소")
			yes.OnClick(func() {
				if manager.Shutdown(true) == nil {
					app.Quit()
				}
				asking.Store(false)
			})
			no.OnClick(func() { asking.Store(false) })
			d.SetDefaultButton(no).SetCancelButton(no).Show()
		}
		return false
	}
	app = application.New(application.Options{
		Name:       "Decision Gateway",
		Services:   []application.Service{application.NewService(&Service{manager: manager})},
		Assets:     application.AssetOptions{Handler: application.AssetFileServerFS(content)},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		ShouldQuit: requestQuit,
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Decision Gateway", Width: 1100, Height: 800, MinWidth: 700, MinHeight: 500, URL: "/"})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		if requestQuit() {
			app.Quit()
		}
	})
	if err := app.Run(); err != nil {
		log.Print(err)
	}
}
