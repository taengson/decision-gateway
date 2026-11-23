package desktop

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func (m *Manager) start(v *version) error {
	m.mu.Lock()
	if m.process != nil {
		m.mu.Unlock()
		return errors.New("already started")
	}
	m.generation++
	p := &child{done: make(chan struct{}), ready: make(chan struct{}), generation: m.generation, version: v}
	m.state = Starting
	m.status = Status{}
	m.startedAt = time.Time{}
	m.process = p
	m.mu.Unlock()
	p.cmd = exec.Command(m.cli, "-config", filepath.Join(m.dir, v.File), "-events-json", "-parent-stdin")
	p.cmd.Stderr = io.Discard
	var e error
	p.stdin, e = p.cmd.StdinPipe()
	if e != nil {
		m.failedStart(p)
		return errors.New("start failed")
	}
	out, e := p.cmd.StdoutPipe()
	if e != nil {
		p.stdin.Close()
		m.failedStart(p)
		return errors.New("start failed")
	}
	if e = p.cmd.Start(); e != nil {
		p.stdin.Close()
		m.failedStart(p)
		return errors.New("start failed")
	}
	go m.consume(p, out)
	select {
	case <-p.ready:
		m.mu.Lock()
		ok := m.process == p && m.state == Running
		m.mu.Unlock()
		if ok {
			return nil
		}
	case <-p.done:
	case <-time.After(15 * time.Second):
		m.stop()
	}
	m.mu.Lock()
	if m.process == nil && m.state != RecoveryFailed {
		m.state = StartFailed
	}
	m.mu.Unlock()
	return errors.New("start failed")
}
func (m *Manager) failedStart(p *child) {
	m.mu.Lock()
	if m.process == p {
		m.process = nil
		m.state = StartFailed
		m.startedAt = time.Time{}
	}
	m.mu.Unlock()
	close(p.done)
}
func (m *Manager) consume(p *child, out io.ReadCloser) {
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), 65536)
	for scanner.Scan() {
		var e Event
		if json.Unmarshal(scanner.Bytes(), &e) == nil {
			m.event(p, e)
		}
	}
	// A malformed oversized line must not leave the child blocked on stdout.
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()
	_ = p.cmd.Wait()
	_ = p.stdin.Close()
	m.mu.Lock()
	if m.process == p {
		m.process = nil
		m.startedAt = time.Time{}
		if m.state == Stopping {
			m.state = Stopped
		} else if m.state == Starting {
			m.state = StartFailed
		} else {
			m.state = Exited
		}
	}
	m.mu.Unlock()
	close(p.done)
}
func (m *Manager) event(p *child, e Event) {
	if e.Version != 1 || len(e.RunID) != 32 || !isHex(e.RunID) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.process != p || p.generation != m.generation {
		return
	}
	if p.runID == "" {
		p.runID = e.RunID
	}
	if p.runID != e.RunID {
		return
	}
	switch e.Type {
	case "ready":
		if m.state == Starting {
			m.state = Running
			close(p.ready)
		}
	case "request":
		if len(e.RequestID) != 32 || !isHex(e.RequestID) || (e.ServerID != "-" && (len(e.ServerID) != 64 || !isHex(e.ServerID))) || e.Status < 100 || e.Status > 599 || e.Duration < 0 {
			return
		}
		// Construct a fresh value rather than forwarding arbitrary producer fields.
		r := Event{Version: 1, RunID: e.RunID, Type: "request", Time: e.Time, RequestID: e.RequestID, ServerID: e.ServerID, Status: e.Status, Duration: e.Duration}
		m.status.Recent = append(m.status.Recent, r)
		if len(m.status.Recent) > 200 {
			m.status.Recent = append([]Event(nil), m.status.Recent[len(m.status.Recent)-200:]...)
		}
	case "snapshot":
		if e.DurationTotal < 0 {
			return
		}
		m.status.Total = e.Total
		m.status.Errors4 = e.Errors4
		m.status.Errors5 = e.Errors5
		m.status.DurationTotal = e.DurationTotal
		m.status.Dropped = e.Dropped
	}
}
func (m *Manager) stop() {
	m.mu.Lock()
	p := m.process
	if p != nil {
		m.state = Stopping
	}
	m.mu.Unlock()
	if p == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(12 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
