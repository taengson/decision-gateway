package desktop

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"decision-gateway/internal/events"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (m *Manager) start(v *version) error {
	c, err := m.readVersion(v)
	if err != nil {
		return err
	}
	cmd := exec.Command(m.cli, "-config", filepath.Join(m.dir, v.File), "-events-json", "-events-version", "2", "-parent-stdin")
	cleanup, secrets, err := m.secretPipe(cmd, c)
	if err != nil {
		return err
	}
	defer cleanup()
	m.mu.Lock()
	if m.process != nil {
		m.mu.Unlock()
		return errors.New("already started")
	}
	m.generation++
	p := &child{done: make(chan struct{}), ready: make(chan struct{}), generation: m.generation, version: v}
	p.pending = make(map[string]chan Event)
	p.services = make(map[string]monitorService)
	for _, mp := range c.Mappings {
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(mp.Prefix)))
		p.services[key] = monitorService{ID: key, Prefix: mp.Prefix, Enabled: mp.Active == nil || *mp.Active}
	}
	m.state = Starting
	m.status = Status{}
	m.startedAt = time.Time{}
	m.process = p
	m.mu.Unlock()
	p.cmd = cmd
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
	if len(secrets) > 0 {
		written := make(chan error, 1)
		go func() {
			_, err := io.Copy(p.stdin, io.MultiReader(bytes.NewReader(secrets), strings.NewReader("\n")))
			written <- err
		}()
		select {
		case err = <-written:
		case <-time.After(15 * time.Second):
			m.stop()
			<-written
			return errors.New("API 키 전달 시간이 초과되었습니다")
		}
		if err != nil {
			m.stop()
			return errors.New("API 키 전달에 실패했습니다")
		}
	}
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
	code := p.startCode
	m.mu.Unlock()
	switch code {
	case "listen_in_use":
		return errors.New("수신 주소의 포트가 이미 사용 중입니다. 서비스 설정에서 다른 포트를 선택하거나 사용 중인 프로그램을 확인하세요")
	case "listen_address_unavailable":
		return errors.New("수신 IP 주소를 사용할 수 없습니다. 서비스 설정에서 이 PC에 할당된 주소를 확인하세요")
	case "listen_failed":
		return errors.New("수신 주소를 열 수 없습니다. IP 주소, 포트와 권한을 확인하세요")
	}
	return errors.New("게이트웨이를 시작하지 못했습니다. 설정과 실행 환경을 확인하세요")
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
	scanner.Buffer(make([]byte, 4096), 8<<20)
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
		if m.monitor != nil {
			m.monitor.end(p.runID)
		}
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
	if (e.Version != 1 && e.Version != 2) || len(e.RunID) != 32 || !isHex(e.RunID) {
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
	if p.eventVersion != 0 && p.eventVersion != e.Version {
		return
	}
	if e.Version == 2 {
		if e.Sequence == 0 || e.Sequence <= p.sequence {
			return
		}
		if m.monitor != nil && e.Sequence > p.sequence+1 {
			m.monitor.gap(e.Time)
		}
		p.sequence = e.Sequence
	}
	p.eventVersion = e.Version
	switch e.Type {
	case "pool_assignments", "pool_reset", "pool_loads", "candidate_load", "control_error":
		if e.Version != 2 || e.ControlID == "" || len(e.ControlID) > 64 {
			return
		}
		if reply := p.pending[e.ControlID]; reply != nil {
			select {
			case reply <- e:
			default:
			}
			delete(p.pending, e.ControlID)
		}
	case "failed":
		if m.state == Starting && (e.Code == "listen_in_use" || e.Code == "listen_address_unavailable" || e.Code == "listen_failed") {
			p.startCode = e.Code
		}
	case "ready":
		if m.state == Starting {
			m.state = Running
			if m.monitor != nil {
				m.monitor.begin(e.RunID, p.version, p.services, e.Version, e.Time)
			}
			close(p.ready)
		}
	case "request_start", "request_update", "request_end":
		if e.Version != 2 || !validObservation(e) {
			return
		}
		if m.monitor != nil {
			m.monitor.observe(Event{Version: 2, RunID: e.RunID, Type: e.Type, Time: e.Time, RequestID: e.RequestID, ServerID: e.ServerID, Status: e.Status, Duration: e.Duration, Telemetry: e.Telemetry}, p.version, p.services)
		}
		if e.Type == "request_end" && m.history != nil {
			prefix := "Gateway / 서비스 미지정"
			if service, ok := p.services[e.ServerID]; ok {
				prefix = service.Prefix
			}
			m.history.enqueue(e, prefix)
		}
		if e.Type != "request_end" {
			return
		}
		fallthrough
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
		if e.DurationTotal < 0 || e.Active < 0 {
			return
		}
		m.status.Total = e.Total
		m.status.Errors4 = e.Errors4
		m.status.Errors5 = e.Errors5
		m.status.DurationTotal = e.DurationTotal
		m.status.Dropped = e.Dropped
		if m.monitor != nil && e.Version == 2 {
			m.monitor.snapshot(e)
		}
	}
}

func (m *Manager) poolControl(kind, prefix string) (Event, error) {
	return m.poolControlCandidate(kind, prefix, "", "")
}

func (m *Manager) poolControlCandidate(kind, prefix, service, alias string) (Event, error) {
	m.mu.Lock()
	p := m.process
	if p == nil || m.state != Running || p.eventVersion != 2 {
		m.mu.Unlock()
		return Event{}, errors.New("실행 중인 Gateway에서 배정 정보를 확인할 수 없습니다")
	}
	p.controlSeq++
	id := fmt.Sprintf("pool-%d", p.controlSeq)
	reply := make(chan Event, 1)
	p.pending[id] = reply
	m.mu.Unlock()

	frame, err := json.Marshal(struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Prefix  string `json:"prefix,omitempty"`
		Service string `json:"service,omitempty"`
		Alias   string `json:"alias,omitempty"`
	}{ID: id, Type: kind, Prefix: prefix, Service: service, Alias: alias})
	if err == nil {
		frame = append(frame, '\n')
		p.controlMu.Lock()
		for len(frame) > 0 && err == nil {
			var n int
			n, err = p.stdin.Write(frame)
			if n == 0 && err == nil {
				err = io.ErrShortWrite
			}
			frame = frame[n:]
		}
		p.controlMu.Unlock()
	}
	if err != nil {
		m.mu.Lock()
		delete(p.pending, id)
		m.mu.Unlock()
		return Event{}, errors.New("Gateway에 배정 정보 요청을 전달하지 못했습니다")
	}

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case event := <-reply:
		if event.ControlError != "" {
			return event, errors.New("Gateway에서 배정 정보를 처리하지 못했습니다")
		}
		return event, nil
	case <-p.done:
		return Event{}, errors.New("Gateway가 종료되어 배정 정보를 확인하지 못했습니다")
	case <-timer.C:
		m.mu.Lock()
		delete(p.pending, id)
		m.mu.Unlock()
		return Event{}, errors.New("배정 정보 응답 시간이 초과되었습니다")
	}
}

func (m *Manager) CandidateLoad(service, alias string) (events.CandidateLoad, error) {
	event, err := m.poolControlCandidate("candidate_load", "", service, alias)
	if err != nil {
		return events.CandidateLoad{}, err
	}
	if len(event.CandidateLoads) != 1 {
		return events.CandidateLoad{}, errors.New("모델 상태 응답이 올바르지 않습니다")
	}
	return event.CandidateLoads[0], nil
}

func (m *Manager) PoolLoads(prefix string) ([]events.CandidateLoad, error) {
	event, err := m.poolControl("pool_loads", prefix)
	if err != nil {
		return nil, err
	}
	return event.CandidateLoads, nil
}

func (m *Manager) PoolAssignments(prefix string) ([]PoolAssignment, error) {
	event, err := m.poolControl("pool_assignments", prefix)
	if err != nil {
		return nil, err
	}
	return event.Assignments, nil
}

func (m *Manager) ResetPoolAssignments(prefix string) error {
	if prefix == "" {
		return errors.New("공통 공개 경로를 확인하세요")
	}
	_, err := m.poolControl("reset_pool_assignments", prefix)
	return err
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
	// The child watches stdin for EOF and performs graceful shutdown on all OSes.
	_ = p.stdin.Close()
	select {
	case <-p.done:
	case <-time.After(12 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
