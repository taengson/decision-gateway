package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"decision-gateway/internal/events"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

type State string

const (
	NeedsConfig    State = "needs_config"
	Stopped        State = "stopped"
	Checking       State = "checking"
	Starting       State = "starting"
	Running        State = "running"
	Stopping       State = "stopping"
	StartFailed    State = "start_failed"
	Exited         State = "exited"
	RecoveryFailed State = "recovery_failed"
)

type Event struct {
	events.Telemetry
	Version        int                     `json:"version"`
	RunID          string                  `json:"run_id"`
	Type           string                  `json:"type"`
	Time           time.Time               `json:"time"`
	RequestID      string                  `json:"request_id"`
	ServerID       string                  `json:"server_id"`
	Status         int                     `json:"status"`
	Duration       int64                   `json:"duration_ns"`
	Code           string                  `json:"code"`
	Total          uint64                  `json:"total"`
	Errors4        uint64                  `json:"errors_4xx"`
	Errors5        uint64                  `json:"errors_5xx"`
	DurationTotal  int64                   `json:"duration_total_ns"`
	Dropped        uint64                  `json:"dropped"`
	ControlID      string                  `json:"control_id,omitempty"`
	PoolPrefix     string                  `json:"pool_prefix,omitempty"`
	Assignments    []events.PoolAssignment `json:"assignments,omitempty"`
	CandidateLoads []events.CandidateLoad  `json:"candidate_loads,omitempty"`
	ControlError   string                  `json:"control_error,omitempty"`
}

type PoolAssignment = events.PoolAssignment
type Status struct {
	State                            State
	RecoveryError                    bool
	Recent                           []Event
	Total, Errors4, Errors5, Dropped uint64
	DurationTotal                    int64
}

// ServiceInfo is a non-secret, human-readable view of one running mapping. It
// intentionally carries no key or certificate content.
type ServiceInfo struct {
	Prefix    string `json:"prefix"`
	Type      string `json:"type"`
	TargetURL string `json:"target_url"`
	Active    bool   `json:"active"`
}

// ViewState is a read-only snapshot obtained under short locks only. It never
// runs the CLI or waits on a child, so status polling cannot be blocked by an
// in-flight check, apply, restart, or child shutdown. It separates the layers
// the plan requires: saved version, actually running version, and whether a
// save is pending apply or a ready-confirmed recovery is available.
type ViewState struct {
	State           State         `json:"state"`
	RecoveryError   bool          `json:"recovery_error"`
	StartedAt       *time.Time    `json:"started_at,omitempty"`
	SavedVersion    string        `json:"saved_version"`
	RunningVersion  string        `json:"running_version"`
	PendingApply    bool          `json:"pending_apply"`
	Recoverable     bool          `json:"recoverable"`
	Services        []ServiceInfo `json:"services"`
	RunningDecision *Decision     `json:"running_decision,omitempty"`

	Total, Errors4, Errors5, Dropped uint64
	DurationTotal                    int64
	Recent                           []Event
}
type version struct {
	File         string            `json:"file"`
	Digest       string            `json:"digest"`
	Fingerprints map[string]string `json:"fingerprints"`
}
type manifest struct {
	Current *version `json:"current"`
	// Previous is retained for compatibility with older saved state; it is not a
	// recovery target because a saved version may never have reached ready.
	Previous *version `json:"previous"`
	// Ready is the last version confirmed running. PrevReady is the ready version
	// that immediately preceded it and is the only valid explicit recovery target.
	Ready     *version `json:"ready,omitempty"`
	PrevReady *version `json:"prev_ready,omitempty"`
}
type child struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	done         chan struct{}
	ready        chan struct{}
	runID        string
	generation   uint64
	version      *version
	startCode    string
	services     map[string]monitorService
	sequence     uint64
	eventVersion int
	controlMu    sync.Mutex
	controlSeq   uint64
	pending      map[string]chan Event
}
type Manager struct {
	op           sync.Mutex
	mu           sync.Mutex
	dir, cli     string
	lock         *os.File
	state        State
	manifest     manifest
	process      *child
	generation   uint64
	status       Status
	vaultNow     func() time.Time
	vault        *vaultSession
	closed       bool
	monitor      *requestMonitor
	history      *historyWriter
	historyError string
	// mu-guarded mirrors of manifest/child fields read by ViewState without the
	// op lock, so polling is never blocked by a long-running manager operation.
	startedAt   time.Time
	savedFile   string
	recoverFile string
}

// Open holds an advisory single-instance lock until Close. cli must be an absolute bundled executable path.
func Open(cli string) (*Manager, error) {
	base, e := os.UserConfigDir()
	if e != nil {
		return nil, errors.New("configuration directory unavailable")
	}
	return OpenAt(cli, filepath.Join(base, "decision-gateway-desktop"))
}

// OpenAt allows a caller to supply an isolated configuration directory.
func OpenAt(cli, dir string) (*Manager, error) {
	if !filepath.IsAbs(cli) || !filepath.IsAbs(dir) {
		return nil, ErrInvalid
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, errors.New("configuration directory unavailable")
	}
	if e := os.Chmod(dir, 0700); e != nil {
		return nil, errors.New("configuration directory unavailable")
	}
	f, e := os.OpenFile(filepath.Join(dir, "instance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, errors.New("instance lock unavailable")
	}
	if e = lockInstance(f); e != nil {
		f.Close()
		return nil, errors.New("another manager is running")
	}
	m := &Manager{dir: dir, cli: cli, lock: f, state: NeedsConfig}
	b, e := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if e == nil {
		if json.Unmarshal(b, &m.manifest) != nil || !validManifest(m.manifest) {
			m.Close()
			return nil, errors.New("invalid saved state")
		}
		if m.manifest.Current != nil {
			m.state = Stopped
		}
	} else if !os.IsNotExist(e) {
		m.Close()
		return nil, errors.New("saved state unavailable")
	}
	m.monitor = newRequestMonitor()
	m.mu.Lock()
	m.syncMirrorsLocked()
	m.mu.Unlock()
	return m, nil
}
func validManifest(m manifest) bool {
	for _, v := range []*version{m.Current, m.Previous, m.Ready, m.PrevReady} {
		if v != nil && (len(v.File) != 37 || filepath.Base(v.File) != v.File || v.File[32:] != ".json" || !isHex(v.File[:32]) || len(v.Digest) != 64 || !isHex(v.Digest)) {
			return false
		}
	}
	return true
}
func isHex(s string) bool { _, e := hex.DecodeString(s); return e == nil }
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.State = m.state
	s.Recent = append([]Event(nil), s.Recent...)
	return s
}

// ViewState returns a read-only snapshot under the short mu lock only. It never
// acquires the op lock, runs the CLI, or waits on a child, so status polling is
// never blocked by an in-flight check, save, apply, restart, or child shutdown.
func (m *Manager) ViewState() ViewState {
	m.mu.Lock()
	vs := ViewState{
		State:         m.state,
		RecoveryError: m.status.RecoveryError,
		SavedVersion:  m.savedFile,
		Recoverable:   m.recoverFile != "",
		Total:         m.status.Total,
		Errors4:       m.status.Errors4,
		Errors5:       m.status.Errors5,
		Dropped:       m.status.Dropped,
		DurationTotal: m.status.DurationTotal,
		Recent:        append([]Event(nil), m.status.Recent...),
	}
	var runV *version
	if m.process != nil {
		runV = m.process.version
		vs.RunningVersion = runV.File
		if !m.startedAt.IsZero() {
			t := m.startedAt
			vs.StartedAt = &t
		}
	}
	vs.PendingApply = m.savedFile != "" && vs.RunningVersion != m.savedFile
	m.mu.Unlock()
	// Reading the running version file resolves target/prefix only; it performs no
	// CLI work and touches no secret content, so it stays outside the lock.
	if runV != nil {
		if c, e := m.readVersion(runV); e == nil {
			vs.RunningDecision = c.Decision
			for _, mp := range c.Mappings {
				active := true
				if mp.Active != nil {
					active = *mp.Active
				}
				vs.Services = append(vs.Services, ServiceInfo{Prefix: mp.Prefix, Type: mp.Type, TargetURL: mp.TargetURL, Active: active})
			}
		}
	}
	return vs
}

// syncMirrorsLocked refreshes the mu-guarded fields ViewState reads. Callers
// hold m.mu; manifest itself is only ever mutated while the op lock is held.
func (m *Manager) syncMirrorsLocked() {
	m.savedFile = ""
	if m.manifest.Current != nil {
		m.savedFile = m.manifest.Current.File
	}
	m.recoverFile = ""
	if m.manifest.PrevReady != nil {
		m.recoverFile = m.manifest.PrevReady.File
	}
	if m.process == nil {
		m.startedAt = time.Time{}
	}
}

// markReady records that v actually reached Running, shifting the ready chain so
// the previous good version becomes the recovery target. A save-only version is
// never marked ready, so it can never be mistaken for the last good run.
func (m *Manager) markReady(v *version) {
	m.mu.Lock()
	changed := m.manifest.Ready == nil || m.manifest.Ready.File != v.File
	if changed {
		m.manifest.PrevReady = m.manifest.Ready
		m.manifest.Ready = v
	}
	m.startedAt = time.Now()
	m.syncMirrorsLocked()
	m.mu.Unlock()
	if changed {
		// Best effort: never kill a healthy child because persistence failed.
		_ = m.persist()
	}
}

// startReady starts v and, only when it reaches ready, records it as the current
// good running version.
func (m *Manager) startReady(v *version) error {
	if err := m.start(v); err != nil {
		return err
	}
	// Complete only deferred vault entries. Never repin certificate/key-file
	// baselines after starting: that could hide a concurrent file replacement.
	for name, value := range v.Fingerprints {
		if !strings.HasPrefix(name, "vault:") || value != deferredVaultFingerprint {
			continue
		}
		if key, err := m.readVaultKey(strings.TrimPrefix(name, "vault:")); err == nil {
			sum := sha256.Sum256([]byte(key))
			v.Fingerprints[name] = hex.EncodeToString(sum[:])
		}
	}
	m.markReady(v)
	return nil
}

// Restart atomically restarts the version that is currently running, rather than
// chaining Stop/Start in the frontend. It never applies a different saved
// version (use Apply for that). Confirmation is required while a child runs. If
// the running version cannot be rebound, the last ready-confirmed version is
// restored so the gateway is not left down.
func (m *Manager) Restart(confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	m.mu.Lock()
	p := m.process
	m.mu.Unlock()
	if p == nil {
		return errors.New("no running version to restart")
	}
	if !confirmed {
		return errors.New("interruption confirmation required")
	}
	v := p.version
	if err := m.verifyVersion(v); err != nil {
		return err
	}
	before := m.manifest
	m.stop()
	if m.startReady(v) == nil {
		return nil
	}
	if rp := before.PrevReady; rp != nil && m.unchanged(rp) && m.startReady(rp) == nil {
		return errors.New("restart failed; previous configuration restored")
	}
	m.recoveryFailed()
	return errors.New("restart failed")
}
func (m *Manager) recoveryFailed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.RecoveryError = true
	if m.process == nil {
		m.state = RecoveryFailed
	}
}
func atomicFile(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	return syncParentDirectory(path)
}
func (m *Manager) persist() error {
	b, e := json.Marshal(m.manifest)
	if e != nil {
		return e
	}
	return atomicFile(filepath.Join(m.dir, "manifest.json"), b)
}
func (m *Manager) writeVersion(c Config) (*version, error) {
	b, e := encode(c)
	if e != nil {
		return nil, e
	}
	var id [16]byte
	if _, e = rand.Read(id[:]); e != nil {
		return nil, errors.New("version creation failed")
	}
	sum := sha256.Sum256(b)
	v := &version{File: hex.EncodeToString(id[:]) + ".json", Digest: hex.EncodeToString(sum[:])}
	if e = atomicFile(filepath.Join(m.dir, v.File), b); e != nil {
		return nil, errors.New("version save failed")
	}
	return v, nil
}
func (m *Manager) readVersion(v *version) (Config, error) {
	if v == nil {
		return Config{}, ErrInvalid
	}
	b, e := os.ReadFile(filepath.Join(m.dir, v.File))
	if e != nil {
		return Config{}, ErrInvalid
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != v.Digest {
		return Config{}, ErrInvalid
	}
	return Import(filepath.Join(m.dir, v.File), "")
}
func (m *Manager) check(v *version) error { return m.checkMode(v, true) }
func (m *Manager) checkMode(v *version, resolve bool) error {
	m.mu.Lock()
	previous := m.state
	m.state = Checking
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.state == Checking {
			m.state = previous
		}
		m.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.cli, "-config", filepath.Join(m.dir, v.File), "-check", "-events-json")
	c, err := m.readVersion(v)
	if err != nil {
		return err
	}
	for _, mapping := range c.Mappings {
		if mapping.APIKeyRef != "" {
			return errors.New("기존 Keychain 참조가 있습니다. 서비스 설정에서 API 키를 새로 입력하세요")
		}
	}
	if issues := MappingIssues(c); len(issues) > 0 {
		return fmt.Errorf("서비스 %d (%s): %s", issues[0].Index+1, issues[0].Prefix, issues[0].Message)
	}
	if resolve {
		cleanup, secrets, err := m.secretPipe(cmd, c)
		if err != nil {
			return err
		}
		defer cleanup()
		if len(secrets) > 0 {
			cmd.Stdin = io.MultiReader(bytes.NewReader(secrets), strings.NewReader("\n"))
		}
	} else {
		cmd.Args = append(cmd.Args, "-check-structure")
	}
	output := &limitedOutput{}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	runErr := cmd.Run()
	var event Event
	if output.overflow || json.Unmarshal(output.buf.Bytes(), &event) != nil || event.Version != 1 || event.Type != "check" || len(event.RunID) != 32 || !isHex(event.RunID) {
		return errors.New("configuration check protocol failed")
	}
	if runErr != nil || event.Code != "valid" {
		switch event.Code {
		case "invalid_listen":
			return errors.New("수신 주소를 확인하세요. 비공개 HTTPS 없이 외부 주소를 사용할 수 없습니다")
		case "invalid_target":
			return errors.New("대상 URL의 IP 주소, 포트 및 프로토콜을 확인하세요")
		case "invalid_api_key":
			return errors.New("API 키 설정과 보관함 잠금 해제를 확인하세요")
		case "overlapping_prefixes":
			return errors.New("공개 경로가 다른 매핑과 겹칩니다")
		case "mapping_required":
			return errors.New("서비스 매핑을 하나 이상 추가하세요")
		default:
			return errors.New("설정 검사에 실패했습니다. 공개 경로, HTTPS 및 매핑을 확인하세요")
		}
	}
	return nil
}

type limitedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (w *limitedOutput) Write(b []byte) (int, error) {
	n := len(b)
	if w.buf.Len()+n > 65536 {
		w.overflow = true
		return n, nil
	}
	_, _ = w.buf.Write(b)
	return n, nil
}

// Check validates through the CLI without changing the saved or running version.
func (m *Manager) Check(c Config) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	v, e := m.writeVersion(c)
	if e != nil {
		return e
	}
	defer os.Remove(filepath.Join(m.dir, v.File))
	return m.checkMode(v, false)
}

// Export requires explicit overwrite confirmation.
func Export(c Config, path string, overwrite bool) error {
	if !filepath.IsAbs(path) {
		return ErrInvalid
	}
	b, e := encode(c)
	if e != nil {
		return e
	}
	if overwrite {
		if e = atomicFile(path, b); e != nil {
			return errors.New("export failed")
		}
		return nil
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errors.New("export failed or destination exists")
	}
	_, e = f.Write(b)
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		os.Remove(path)
		return errors.New("export failed")
	}
	return nil
}

// Save stores a checked version without interrupting a running process.
func (m *Manager) Save(c Config) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.save(c)
}

// save requires the operation lock; vault key registration shares this transaction.
func (m *Manager) save(c Config) error {
	if m.closed {
		return errors.New("manager closed")
	}
	v, e := m.prepareMode(c, false)
	if e != nil {
		return e
	}
	old := m.manifest
	m.manifest.Previous = m.manifest.Current
	m.manifest.Current = v
	if e = m.persist(); e != nil {
		m.manifest = old
		return errors.New("save failed")
	}
	m.mu.Lock()
	if m.process == nil {
		m.state = Stopped
	}
	m.syncMirrorsLocked()
	m.mu.Unlock()
	return nil
}
func (m *Manager) Saved() (Config, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return Config{}, errors.New("manager closed")
	}
	return m.readVersion(m.manifest.Current)
}

// DiagnosticConfig refuses to diagnose a saved version different from the
// currently running one, rather than mislabel its target as active.
func (m *Manager) DiagnosticConfig() (Config, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return Config{}, errors.New("manager closed")
	}
	m.mu.Lock()
	p := m.process
	m.mu.Unlock()
	if p != nil && (m.manifest.Current == nil || p.version.File != m.manifest.Current.File) {
		return Config{}, errors.New("saved configuration is not running; apply it before diagnostics")
	}
	return m.readVersion(m.manifest.Current)
}
func (m *Manager) prepare(c Config) (*version, error) { return m.prepareMode(c, true) }
func (m *Manager) prepareMode(c Config, resolve bool) (*version, error) {
	v, e := m.writeVersion(c)
	if e != nil {
		return nil, e
	}
	if e = m.checkMode(v, false); e == nil && resolve {
		e = m.check(v)
	}
	if e != nil {
		os.Remove(filepath.Join(m.dir, v.File))
		return nil, e
	}
	if resolve {
		v.Fingerprints, e = fingerprintsWithReader(c, m.readVaultKey)
	} else {
		v.Fingerprints, e = fingerprintsForSave(c)
	}
	if e != nil {
		os.Remove(filepath.Join(m.dir, v.File))
		return nil, e
	}
	return v, nil
}
func (m *Manager) unchanged(v *version) bool { return m.verifyVersion(v) == nil }
func (m *Manager) verifyVersion(v *version) error {
	c, e := m.readVersion(v)
	if e != nil {
		return e
	}
	if c.Private != nil && c.Private.AccessPolicyRef != "" {
		return errors.New("이전 접속 허용 목록은 현재 버전에서 적용할 수 없습니다. 화면에서 HTTP 전환을 선택하고 설정을 저장하세요")
	}
	fp, e := fingerprintsWithReader(c, m.readVaultKey)
	if e != nil {
		return e
	}
	expected := make(map[string]string, len(v.Fingerprints))
	for key, value := range v.Fingerprints {
		if strings.HasPrefix(key, "vault:") && value == deferredVaultFingerprint {
			value = fp[key]
		}
		expected[key] = value
	}
	if !reflect.DeepEqual(fp, expected) {
		return errors.New("configuration or referenced file changed")
	}
	return m.check(v)
}

// Apply checks first. Confirmation is required only if a child must be interrupted.
func (m *Manager) Apply(c Config, confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	v, e := m.prepare(c)
	if e != nil {
		return e
	}
	m.mu.Lock()
	running := m.process != nil
	m.mu.Unlock()
	if running && !confirmed {
		os.Remove(filepath.Join(m.dir, v.File))
		return errors.New("interruption confirmation required")
	}
	old := m.manifest.Current
	m.mu.Lock()
	if m.process != nil {
		old = m.process.version
	}
	m.mu.Unlock()
	if running {
		m.stop()
	}
	if e = m.startReady(v); e != nil {
		if running && old != nil {
			if !m.unchanged(old) || m.startReady(old) != nil {
				m.recoveryFailed()
				return errors.New("start and recovery failed")
			}
		}
		m.mu.Lock()
		m.syncMirrorsLocked()
		m.mu.Unlock()
		return e
	}
	before := m.manifest
	m.manifest.Previous = old
	m.manifest.Current = v
	if m.persist() != nil {
		m.manifest = before
		m.stop()
		if running && old != nil {
			if !m.unchanged(old) || m.startReady(old) != nil {
				m.recoveryFailed()
			}
		}
		m.mu.Lock()
		m.syncMirrorsLocked()
		m.mu.Unlock()
		return errors.New("save failed")
	}
	m.mu.Lock()
	m.syncMirrorsLocked()
	m.mu.Unlock()
	return nil
}
func (m *Manager) Start() error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	if m.manifest.Current == nil {
		return errors.New("configuration required")
	}
	if err := m.verifyVersion(m.manifest.Current); err != nil {
		return err
	}
	return m.startReady(m.manifest.Current)
}
func (m *Manager) Stop(confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	m.mu.Lock()
	exists := m.process != nil
	m.mu.Unlock()
	if exists && !confirmed {
		return errors.New("interruption confirmation required")
	}
	m.stop()
	return nil
}

// Recover restores the last ready-confirmed version, never a version that was
// only saved. It uses PrevReady as the target so a save-only version can never be
// mistaken for the previous good run.
func (m *Manager) Recover(confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	v := m.manifest.PrevReady
	if v == nil || !m.unchanged(v) {
		m.recoveryFailed()
		return errors.New("previous configuration unavailable or changed")
	}
	m.mu.Lock()
	running := m.process != nil
	var left *version
	if m.process != nil {
		left = m.process.version
	}
	m.mu.Unlock()
	if running && !confirmed {
		return errors.New("interruption confirmation required")
	}
	before := m.manifest
	m.stop()
	if m.startReady(v) != nil {
		m.recoveryFailed()
		return errors.New("recovery failed")
	}
	m.manifest.Current = v
	m.manifest.Previous = before.Ready
	if m.persist() != nil {
		m.manifest = before
		m.stop()
		if left != nil && m.unchanged(left) && m.startReady(left) == nil {
			m.mu.Lock()
			m.syncMirrorsLocked()
			m.mu.Unlock()
			return errors.New("recovery save failed; previous run restored")
		}
		m.recoveryFailed()
		return errors.New("recovery save failed")
	}
	m.mu.Lock()
	m.syncMirrorsLocked()
	m.mu.Unlock()
	return nil
}

// Close refuses to interrupt a child; callers must explicitly confirm shutdown.
func (m *Manager) Close() error { return m.Shutdown(false) }
func (m *Manager) Shutdown(confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return nil
	}
	m.mu.Lock()
	running := m.process != nil
	m.mu.Unlock()
	if running && !confirmed {
		return errors.New("interruption confirmation required")
	}
	m.stop()
	m.mu.Lock()
	history := m.history
	m.history = nil
	m.mu.Unlock()
	if history != nil {
		history.close()
	}
	if m.vault != nil {
		m.vault.erase()
		m.vault = nil
	}
	m.closed = true
	unlockInstance(m.lock)
	return m.lock.Close()
}
