package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

const maxLiveSDP = 128 << 10
const maxLiveJSON = 192 << 10
const maxLiveJPEG = 1 << 20

type liveStart struct {
	ViewerID string          `json:"viewerId"`
	ICE      json.RawMessage `json:"iceServers,omitempty"`
}
type liveSession struct {
	viewerID string
	cancel   context.CancelFunc
	done     chan struct{}
}
type liveMediaSource struct {
	url      string
	dir      string
	active   func() bool
	diagnose func(stage, code string)
}
type liveControl struct {
	ViewerID      string          `json:"viewerId"`
	Mode          string          `json:"mode"`
	Expires       int64           `json:"expiresAt"`
	ICE           json.RawMessage `json:"iceServers"`
	Answer        string          `json:"answer,omitempty"`
	AnswerOfferID string          `json:"answerOfferId,omitempty"`
}
type liveWire struct {
	Type      string `json:"type"`
	State     string `json:"state,omitempty"`
	Transport string `json:"transport,omitempty"`
	Reason    string `json:"reason,omitempty"`
	SDP       string `json:"sdp,omitempty"`
	Mode      string `json:"mode,omitempty"`
	OfferID   string `json:"offerId,omitempty"`
}
type liveState struct {
	ViewerID  string `json:"viewerId"`
	State     string `json:"state"`
	Transport string `json:"transport"`
	Reason    string `json:"reason"`
	Offer     string `json:"offer"`
	OfferID   string `json:"offerId,omitempty"`
}

func validLiveICE(data json.RawMessage) bool {
	if len(data) > 32<<10 {
		return false
	}
	var servers []struct {
		URLs       json.RawMessage `json:"urls"`
		Username   string          `json:"username"`
		Credential string          `json:"credential"`
	}
	if json.Unmarshal(data, &servers) != nil || len(servers) > 8 {
		return false
	}
	for _, s := range servers {
		var urls []string
		var one string
		if json.Unmarshal(s.URLs, &one) == nil {
			urls = []string{one}
		} else if json.Unmarshal(s.URLs, &urls) != nil {
			return false
		}
		if len(urls) == 0 || len(urls) > 8 || len(s.Username) > 4096 || len(s.Credential) > 4096 {
			return false
		}
		for _, u := range urls {
			if len(u) > 4096 || !(strings.HasPrefix(u, "stun:") || strings.HasPrefix(u, "stuns:") || strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:")) {
				return false
			}
		}
	}
	return true
}

func (m *Manager) startLive(ctx context.Context, env Envelope) error {
	if err := m.validateCommand(env); err != nil {
		return err
	}
	var start liveStart
	if len(env.Payload) > maxLiveJSON || json.Unmarshal(env.Payload, &start) != nil || !uuidPattern.MatchString(start.ViewerID) {
		return errors.New("invalid live.start")
	}
	m.recordRunLiveDiagnostic(env.RunID, env.AttemptID, start.ViewerID, "command_received", "none")
	if len(start.ICE) == 0 {
		start.ICE = json.RawMessage(`[]`)
	}
	if !validLiveICE(start.ICE) {
		m.recordRunLiveDiagnostic(env.RunID, env.AttemptID, start.ViewerID, "command_rejected", "invalid_ice")
		return errors.New("invalid live ICE configuration")
	}
	m.mu.Lock()
	r, exists := m.records[env.AttemptID]
	active := exists && r.RunID == env.RunID && r.holdsSlot() && (r.Phase == "accepted" || r.Phase == "running") && !r.CancelRequested
	m.mu.Unlock()
	if !active {
		m.recordRunLiveDiagnostic(env.RunID, env.AttemptID, start.ViewerID, "command_rejected", "attempt_inactive")
		return errors.New("live attempt is not active")
	}
	if r.Kind == workspaceLoginVerificationKind || r.Author != nil && !authorWantsBrowser(r.Author) {
		m.recordRunLiveDiagnostic(env.RunID, env.AttemptID, start.ViewerID, "command_rejected", "author_browser_disabled")
		return errors.New("live attempt is not active")
	}
	m.liveMu.Lock()
	if m.live == nil {
		m.live = make(map[string]*liveSession)
	}
	previous := m.live[r.AttemptID]
	if previous != nil && previous.viewerID == start.ViewerID {
		m.liveMu.Unlock()
		return nil
	}
	if previous != nil {
		previous.cancel()
	}
	liveCtx, cancel := context.WithCancel(ctx)
	session := &liveSession{start.ViewerID, cancel, make(chan struct{})}
	m.live[r.AttemptID] = session
	m.wg.Add(1)
	m.liveMu.Unlock()
	go func() {
		defer m.wg.Done()
		defer m.recordRunLiveDiagnostic(r.RunID, r.AttemptID, start.ViewerID, "closed", "none")
		defer cancel()
		defer close(session.done)
		defer func() {
			m.liveMu.Lock()
			if m.live[r.AttemptID] == session {
				delete(m.live, r.AttemptID)
			}
			m.liveMu.Unlock()
		}()
		// Prevent the old session's final lease revocation overwriting its successor.
		if previous != nil {
			select {
			case <-previous.done:
			case <-liveCtx.Done():
				return
			}
		}
		_ = m.mediaSession(liveCtx, r, start) // Media failure never changes Run result; no secrets/errors logged.
	}()
	return nil
}

func (m *Manager) stopLive(env Envelope) error {
	if err := m.validateCommand(env); err != nil {
		return err
	}
	var stop liveStart
	if json.Unmarshal(env.Payload, &stop) != nil || !uuidPattern.MatchString(stop.ViewerID) {
		return errors.New("invalid live.stop")
	}
	m.mu.Lock()
	r, found := m.records[env.AttemptID]
	m.mu.Unlock()
	if found && r.RunID != env.RunID {
		return errors.New("live Run mismatch")
	}
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if session := m.live[env.AttemptID]; session != nil && session.viewerID == stop.ViewerID {
		session.cancel()
	}
	return nil
}

func (m *Manager) stopAttemptLive(attemptID string) {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if s := m.live[attemptID]; s != nil {
		s.cancel()
	}
}

func liveRead(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid live file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("live file limit exceeded")
	}
	return data, err
}

func writeLiveControl(root *os.Root, control liveControl) error {
	data, err := json.Marshal(control)
	if err != nil {
		return err
	}
	name := ".control-" + newID()
	// The live directory is private to the attempt and its sandboxed test UID.
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(name, "control.json")
}

func (m *Manager) mediaSession(ctx context.Context, r record, start liveStart) error {
	wsURL := "ws" + strings.TrimPrefix(m.cfg.ServerURL, "http") + "/api/manager/runs/" + r.RunID + "/live?attemptId=" + url.QueryEscape(r.AttemptID) + "&viewerId=" + url.QueryEscape(start.ViewerID)
	source := liveMediaSource{url: wsURL, dir: m.taskDir(r), active: func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		current := m.records[r.AttemptID]
		return current.holdsSlot() && current.Phase != "collecting" && !current.CancelRequested
	}, diagnose: func(stage, code string) {
		m.recordRunLiveDiagnostic(r.RunID, r.AttemptID, start.ViewerID, stage, code)
	}}
	return m.mediaSessionFor(ctx, source, start)
}

func (m *Manager) mediaSessionFor(ctx context.Context, source liveMediaSource, start liveStart) (failure error) {
	r := &liveRelay{source: source, failureCode: "media_connect_failed",
		control: liveControl{ViewerID: start.ViewerID, Mode: "webrtc", ICE: start.ICE}}
	r.report("media_connecting", "none")
	defer func() {
		if failure != nil && ctx.Err() == nil {
			r.report("media_failed", r.failureCode)
		}
	}()
	conn, err := m.dialMedia(ctx, source.url)
	if err != nil {
		return err
	}
	r.conn, r.failureCode = conn, "media_stream_failed"
	r.report("media_connected", "none")
	defer conn.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	incoming, disconnected := readLiveWires(conn, done)
	defer r.closeRoot()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-disconnected:
			return errors.New("live media disconnected")
		case v := <-incoming:
			if err := r.receive(v); err != nil {
				return err
			}
		case now := <-ticker.C:
			if !source.active() {
				_ = r.send(liveWire{Type: "state", State: "ended"})
				return nil
			}
			if err := r.tick(now); err != nil {
				return err
			}
		}
	}
}

func (m *Manager) dialMedia(ctx context.Context, url string) (*websocket.Conn, error) {
	cfg, err := websocket.NewConfig(url, m.cfg.ServerURL)
	if err != nil {
		return nil, err
	}
	cfg.TlsConfig = m.tlsConfig
	cfg.Header.Set("Authorization", "Bearer "+m.cfg.Token)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := cfg.DialContext(ctx)
	if err != nil {
		return nil, err
	}
	conn.MaxPayloadBytes = maxLiveJSON
	return conn, nil
}

// readLiveWires ends the session when the peer goes quiet or outruns the relay.
func readLiveWires(conn *websocket.Conn, done <-chan struct{}) (<-chan liveWire, <-chan struct{}) {
	incoming := make(chan liveWire, 8)
	disconnected := make(chan struct{})
	go func() {
		defer close(disconnected)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(35 * time.Second))
			var v liveWire
			if websocket.JSON.Receive(conn, &v) != nil {
				return
			}
			select {
			case incoming <- v:
			case <-done:
				return
			default:
				return
			}
		}
	}()
	return incoming, disconnected
}

// liveRelay carries one viewer's signalling and frames between the Server and
// the Worker's live directory. Only the session loop uses it.
type liveRelay struct {
	source              liveMediaSource
	conn                *websocket.Conn
	root                *os.Root
	control             liveControl
	binding             liveOfferBinding
	nextLease, nextPing time.Time
	lastState           string
	lastFrameMod        time.Time
	failureCode         string
	reported            map[string]bool
}

func (r *liveRelay) report(stage, code string) {
	if r.source.diagnose != nil {
		r.source.diagnose(stage, code)
	}
}

func (r *liveRelay) reportOnce(stage string) {
	if !r.reported[stage] {
		r.report(stage, "none")
		if r.reported == nil {
			r.reported = map[string]bool{}
		}
		r.reported[stage] = true
	}
}

func (r *liveRelay) send(v any) error {
	_ = r.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return websocket.JSON.Send(r.conn, v)
}

func (r *liveRelay) receive(v liveWire) error {
	switch v.Type {
	case "pong":
	case "answer":
		if v.SDP == "" || len(v.SDP) > maxLiveSDP {
			return errors.New("invalid live answer")
		}
		if r.control.Mode == "webrtc" && r.binding.acceptsAnswer(v) {
			r.control.Answer = v.SDP
			r.control.AnswerOfferID = v.OfferID
			r.nextLease = time.Time{}
		}
	case "mode":
		if v.Mode != "webrtc" && v.Mode != "jpeg" {
			return errors.New("invalid live mode")
		}
		if v.Mode != r.control.Mode {
			r.control.Mode = v.Mode
			r.binding.clear(&r.control)
			r.nextLease = time.Time{}
			r.lastState = ""
			r.lastFrameMod = time.Time{}
		}
	default:
		return errors.New("unsupported live media message")
	}
	return nil
}

func (r *liveRelay) tick(now time.Time) error {
	if !now.Before(r.nextPing) {
		if err := r.send(liveWire{Type: "ping"}); err != nil {
			return err
		}
		r.nextPing = now.Add(10 * time.Second)
	}
	if !r.openRoot() {
		return nil // start may arrive just before prepare.
	}
	if !now.Before(r.nextLease) {
		if err := r.renewLease(now); err != nil {
			return err
		}
		r.reportOnce("control_written")
	}
	if err := r.forwardState(now); err != nil {
		return err
	}
	if r.control.Mode == "jpeg" && !r.binding.paused {
		return r.forwardFrame()
	}
	return nil
}

func (r *liveRelay) openRoot() bool {
	if r.root != nil {
		return true
	}
	task, err := os.OpenRoot(r.source.dir)
	if err != nil {
		return false
	}
	defer task.Close()
	if info, err := task.Lstat("live"); err == nil && info.IsDir() {
		r.root, _ = task.OpenRoot("live")
	}
	return r.root != nil
}

func (r *liveRelay) closeRoot() {
	if r.root != nil {
		r.control.Expires = 0
		_ = writeLiveControl(r.root, r.control)
		r.root.Close()
	}
}

func (r *liveRelay) renewLease(now time.Time) error {
	r.control.Expires = now.Add(30 * time.Second).UnixMilli()
	if err := writeLiveControl(r.root, r.control); err != nil {
		r.failureCode = "control_write_failed"
		return err
	}
	r.nextLease = now.Add(5 * time.Second)
	return nil
}

func (r *liveRelay) forwardState(now time.Time) error {
	data, err := liveRead(r.root, "state.json", maxLiveJSON)
	var state liveState
	if err != nil || json.Unmarshal(data, &state) != nil || state.ViewerID != r.control.ViewerID || state.Transport != r.control.Mode {
		return nil
	}
	// JPEG does not negotiate offers. A stale ID cannot bind an answer.
	if r.control.Mode != "webrtc" {
		state.Offer, state.OfferID = "", ""
	}
	messages, dirty, err := r.binding.plan(state, &r.control, string(data) != r.lastState)
	if err != nil {
		return err
	}
	if dirty {
		if err := r.renewLease(now); err != nil {
			return err
		}
	}
	for _, message := range messages {
		if err := r.send(message); err != nil {
			return err
		}
		if message.Type == "state" {
			r.reportOnce("state_forwarded")
		}
	}
	r.lastState = string(data)
	return nil
}

func (r *liveRelay) forwardFrame() error {
	name := r.control.ViewerID + ".jpg"
	info, err := r.root.Lstat(name)
	if err != nil || info.ModTime().Equal(r.lastFrameMod) {
		return nil
	}
	frame, err := liveRead(r.root, name, maxLiveJPEG)
	if err != nil || !completeJPEG(frame) {
		return nil
	}
	_ = r.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := websocket.Message.Send(r.conn, frame); err != nil {
		r.failureCode = "frame_send_failed"
		return err
	}
	r.reportOnce("frame_forwarded")
	r.lastFrameMod = info.ModTime()
	return nil
}

func completeJPEG(frame []byte) bool {
	return len(frame) >= 4 && bytes.HasPrefix(frame, []byte{0xff, 0xd8}) && bytes.HasSuffix(frame, []byte{0xff, 0xd9})
}
