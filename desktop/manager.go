package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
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
	Version       int       `json:"version"`
	RunID         string    `json:"run_id"`
	Type          string    `json:"type"`
	Time          time.Time `json:"time"`
	RequestID     string    `json:"request_id"`
	ServerID      string    `json:"server_id"`
	Status        int       `json:"status"`
	Duration      int64     `json:"duration_ns"`
	Code          string    `json:"code"`
	Total         uint64    `json:"total"`
	Errors4       uint64    `json:"errors_4xx"`
	Errors5       uint64    `json:"errors_5xx"`
	DurationTotal int64     `json:"duration_total_ns"`
	Dropped       uint64    `json:"dropped"`
}
type Status struct {
	State                            State
	RecoveryError                    bool
	Recent                           []Event
	Total, Errors4, Errors5, Dropped uint64
	DurationTotal                    int64
}
type version struct {
	File         string            `json:"file"`
	Digest       string            `json:"digest"`
	Fingerprints map[string]string `json:"fingerprints"`
}
type manifest struct {
	Current  *version `json:"current"`
	Previous *version `json:"previous"`
}
type child struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	done       chan struct{}
	ready      chan struct{}
	runID      string
	generation uint64
	version    *version
}
type Manager struct {
	op         sync.Mutex
	mu         sync.Mutex
	dir, cli   string
	lock       *os.File
	state      State
	manifest   manifest
	process    *child
	generation uint64
	status     Status
	closed     bool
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
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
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
	return m, nil
}
func validManifest(m manifest) bool {
	for _, v := range []*version{m.Current, m.Previous} {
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
	d, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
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
func (m *Manager) check(v *version) error {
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
	output := &limitedOutput{}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return errors.New("configuration check failed")
	}
	var event Event
	if output.overflow || json.Unmarshal(output.buf.Bytes(), &event) != nil || event.Version != 1 || event.Type != "check" || event.Code != "valid" || len(event.RunID) != 32 || !isHex(event.RunID) {
		return errors.New("configuration check protocol failed")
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
	return m.check(v)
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
	if m.closed {
		return errors.New("manager closed")
	}
	v, e := m.prepare(c)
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
func (m *Manager) prepare(c Config) (*version, error) {
	v, e := m.writeVersion(c)
	if e != nil {
		return nil, e
	}
	if e = m.check(v); e != nil {
		os.Remove(filepath.Join(m.dir, v.File))
		return nil, e
	}
	v.Fingerprints, e = fingerprints(c)
	if e != nil {
		os.Remove(filepath.Join(m.dir, v.File))
		return nil, e
	}
	return v, nil
}
func (m *Manager) unchanged(v *version) bool {
	c, e := m.readVersion(v)
	if e != nil {
		return false
	}
	fp, e := fingerprints(c)
	return e == nil && reflect.DeepEqual(fp, v.Fingerprints) && m.check(v) == nil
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
	if e = m.start(v); e != nil {
		if running && old != nil {
			if !m.unchanged(old) || m.start(old) != nil {
				m.recoveryFailed()
				return errors.New("start and recovery failed")
			}
		}
		return errors.New("start failed")
	}
	before := m.manifest
	m.manifest.Previous = old
	m.manifest.Current = v
	if m.persist() != nil {
		m.manifest = before
		m.stop()
		if running && old != nil {
			if !m.unchanged(old) || m.start(old) != nil {
				m.recoveryFailed()
			}
		}
		return errors.New("save failed")
	}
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
	if !m.unchanged(m.manifest.Current) {
		return errors.New("configuration or referenced file changed")
	}
	return m.start(m.manifest.Current)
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
func (m *Manager) Recover(confirmed bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	v := m.manifest.Previous
	if v == nil || !m.unchanged(v) {
		m.recoveryFailed()
		return errors.New("previous configuration unavailable or changed")
	}
	m.mu.Lock()
	running := m.process != nil
	m.mu.Unlock()
	if running && !confirmed {
		return errors.New("interruption confirmation required")
	}
	m.stop()
	if m.start(v) != nil {
		m.recoveryFailed()
		return errors.New("recovery failed")
	}
	old := m.manifest
	m.manifest.Current, m.manifest.Previous = v, m.manifest.Current
	if m.persist() != nil {
		m.manifest = old
		m.stop()
		m.recoveryFailed()
		return errors.New("recovery save failed")
	}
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
	m.closed = true
	syscall.Flock(int(m.lock.Fd()), syscall.LOCK_UN)
	return m.lock.Close()
}
