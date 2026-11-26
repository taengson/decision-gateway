package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"decision-gateway/desktop"
	"decision-gateway/internal/apikey"
	"decision-gateway/internal/keychain"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

type Service struct {
	manager             *desktop.Manager
	diagMu              sync.Mutex
	diagCancel          func()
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

func (s *Service) NewConfig() desktop.Config { return desktop.NewConfig() }
func (s *Service) StoreAPIKey(value string) (string, error) {
	value, err := apikey.Normalize(value)
	if err != nil {
		return "", err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errors.New("API 키 참조를 생성하지 못했습니다")
	}
	ref := hex.EncodeToString(id[:])
	if err := keychain.Store(ref, value); err != nil {
		return "", err
	}
	return ref, nil
}
func (s *Service) Saved() (desktop.Config, error) { return s.manager.Saved() }
func (s *Service) Status() desktop.Status         { return s.manager.Status() }
func (s *Service) ViewState() desktop.ViewState   { return s.manager.ViewState() }
func (s *Service) Import(path, tlsDir string) (desktop.Config, error) {
	return desktop.Import(path, tlsDir)
}
func (s *Service) Export(c desktop.Config, path string, overwrite bool) error {
	return desktop.Export(c, path, overwrite)
}
func (s *Service) Check(c desktop.Config) error                 { return s.manager.Check(c) }
func (s *Service) Save(c desktop.Config) error                  { return s.manager.Save(c) }
func (s *Service) Apply(c desktop.Config, confirmed bool) error { return s.manager.Apply(c, confirmed) }
func (s *Service) Start() error                                 { return s.manager.Start() }
func (s *Service) Restart(confirmed bool) error                 { return s.manager.Restart(confirmed) }
func (s *Service) Stop(confirmed bool) error                    { return s.manager.Stop(confirmed) }
func (s *Service) Recover(confirmed bool) error                 { return s.manager.Recover(confirmed) }

func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	// The build must place the matching CLI next to the application executable.
	manager, err := desktop.Open(filepath.Join(filepath.Dir(exe), "decision-gateway"))
	if err != nil {
		log.Fatal(err)
	}
	defer manager.Shutdown(true)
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
