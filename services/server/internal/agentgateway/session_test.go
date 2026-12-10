package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const (
	testNodePath    = "/corgi/v1/nodes/node-1"
	testSessionPath = testNodePath + "/sessions/session-1"
)

type heartbeatFixture struct {
	Type          string   `json:"type"`
	Seq           int64    `json:"seq"`
	WaitSeconds   int      `json:"wait_seconds"`
	Leases        []Lease  `json:"leases"`
	Draining      bool     `json:"draining"`
	ReadyModelIDs []string `json:"ready_model_ids"`
}

func newSessionTestNode(t *testing.T, handler http.HandlerFunc) *Node {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer node-token" || r.Header.Get("X-Gateway-User-ID") != "" ||
			r.URL.RawQuery != "" {
			t.Errorf("%s: unexpected node identity headers or query", r.URL.Path)
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	node, err := NewNode(server.URL+"/corgi", "node-1", "node-token")
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func startTestNodeSession(t *testing.T, node *Node, opts SessionOptions) *NodeSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	session := node.StartSession(ctx, opts)
	t.Cleanup(func() {
		cancel()
		session.Wait()
	})
	return session
}

func requireSessionValue[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value, ok := <-values:
		if ok {
			return value
		}
		t.Fatal("session events closed before the expected message")
	case <-time.After(5 * time.Second):
		t.Fatal("no session message within five seconds")
	}
	var zero T
	return zero
}

func openTestSession(t *testing.T, w http.ResponseWriter, r *http.Request, id string, epoch, interval int) {
	t.Helper()
	checkRequestBody(t, r, `{"protocol_version":1,"client_name":"whippet","client_version":"1","transport_fallbacks":0}`)
	path := strings.TrimPrefix(testNodePath, "/corgi") + "/sessions/" + id
	json.NewEncoder(w).Encode(map[string]any{
		"session_id": id, "epoch": epoch, "heartbeat_interval_seconds": interval,
		"lease_ttl_seconds": 60, "poll_wait_max_seconds": 25,
		"transports": map[string]string{"websocket": path + "/stream", "long_poll": path + "/poll"},
	})
}

func upgradeTestSession(t *testing.T, w http.ResponseWriter, r *http.Request) *websocket.Conn {
	t.Helper()
	upgrade := websocket.Upgrader{Subprotocols: []string{"corgi.session.v1"}}
	conn, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		t.Errorf("upgrade: %v", err)
	} else if conn.Subprotocol() != "corgi.session.v1" {
		t.Error("missing Corgi session subprotocol")
	}
	return conn
}

func unexpectedSessionRequest(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	t.Errorf("unexpected node route %s %s", r.Method, r.URL.Path)
	http.NotFound(w, r)
}

func TestNodeSessionWebSocket(t *testing.T) {
	beats := make(chan heartbeatFixture, 8)
	deleted := make(chan struct{}, 1)
	node := newSessionTestNode(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + testNodePath + "/register":
			checkRequestBody(t, r, `{"capabilities":["whippet.author"],"ready_model_ids":["model-1"],"draining":false}`)
			io.WriteString(w, `{}`)
		case "POST " + testNodePath + "/sessions":
			openTestSession(t, w, r, "session-1", 1, 1)
		case "GET " + testSessionPath + "/stream":
			conn := upgradeTestSession(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			woke := false
			for {
				var beat heartbeatFixture
				if err := conn.ReadJSON(&beat); err != nil {
					return
				}
				select {
				case beats <- beat:
				default:
					t.Error("heartbeat fixture is not being read")
				}
				switch {
				case beat.Seq == 1:
					if err := conn.WriteJSON(map[string]any{
						"type": "state", "ack": beat.Seq,
						"assignments": []map[string]any{{
							"task_id": "task-1", "attempt_id": "attempt-1", "lease_version": 3, "cancel_requested": true,
						}},
						"session": map[string]any{"session_id": "session-1", "epoch": 1, "wake_reason": "lease"},
					}); err != nil {
						t.Errorf("write state: %v", err)
					}
				case beat.Draining && !woke:
					woke = true
					if err := conn.WriteJSON(map[string]string{"type": "wake"}); err != nil {
						t.Errorf("write wake: %v", err)
					}
				}
			}
		case "DELETE " + testSessionPath:
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		default:
			unexpectedSessionRequest(t, w, r)
		}
	})
	lease := Lease{AttemptID: "attempt-1", Version: 3}
	session := startTestNodeSession(t, node, SessionOptions{
		Capabilities: []string{"whippet.author"}, ReadyModelIDs: []string{"model-1"}, Leases: []Lease{lease},
	})
	first := requireSessionValue(t, beats)
	event := requireSessionValue(t, session.Events())
	if first.Type != "heartbeat" || first.Seq != 1 || first.Draining || !reflect.DeepEqual(first.Leases, []Lease{lease}) ||
		!reflect.DeepEqual(first.ReadyModelIDs, []string{"model-1"}) {
		t.Fatalf("initial heartbeat = %+v", first)
	}
	if state := event.State; event.Wake || state == nil || state.Session.Transport != "websocket" ||
		state.Ack == nil || *state.Ack != first.Seq || len(state.Assignments) != 1 ||
		state.Assignments[0].Lease != lease || !state.Assignments[0].CancelRequested {
		t.Fatalf("state event = %+v", event)
	}
	second := requireSessionValue(t, beats)
	if second.Seq != 2 || !reflect.DeepEqual(second.Leases, []Lease{lease}) {
		t.Fatalf("periodic heartbeat = %+v", second)
	}
	session.UpdateHeartbeat(nil, true)
	for beat := requireSessionValue(t, beats); ; beat = requireSessionValue(t, beats) {
		if beat.Draining {
			if beat.Seq <= second.Seq || beat.Leases == nil || len(beat.Leases) != 0 {
				t.Fatalf("updated heartbeat = %+v", beat)
			}
			break
		}
	}
	if wake := requireSessionValue(t, session.Events()); !wake.Wake || wake.State != nil {
		t.Fatalf("standalone wake = %+v", wake)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	requireSessionValue(t, deleted)
}

func TestNodeSessionFallsBackToLongPoll(t *testing.T) {
	for _, status := range []int{400, 403, 426, 502} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var upgrades atomic.Int32
			var polls atomic.Int32
			activePoll := make(chan struct{}, 1)
			deleted := make(chan struct{}, 1)
			node := newSessionTestNode(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST " + testNodePath + "/register":
					checkRequestBody(t, r, `{"capabilities":["whippet.author.external"],"ready_model_ids":[],"draining":false}`)
					io.WriteString(w, `{}`)
				case "POST " + testNodePath + "/sessions":
					openTestSession(t, w, r, "session-1", 1, 6)
				case "GET " + testSessionPath + "/stream":
					upgrades.Add(1)
					http.Error(w, "proxy does not upgrade", status)
				case "POST " + testSessionPath + "/poll":
					switch polls.Add(1) {
					case 1:
						if upgrades.Load() != 1 {
							t.Error("poll began before the WebSocket attempt")
						}
						checkRequestBody(t, r, `{"leases":[{"attempt_id":"attempt-1","lease_version":3}],
							"ready_model_ids":[],"draining":false,"wait_seconds":3}`)
						io.WriteString(w, `{"assignments":[{"task_id":"task-1","attempt_id":"attempt-1","lease_version":3}],
							"work_available":true,"session":{"session_id":"session-1","epoch":1,"wake_reason":"work"}}`)
					case 2:
						checkRequestBody(t, r, `{"leases":[{"attempt_id":"attempt-1","lease_version":3}],
							"ready_model_ids":[],"draining":false,"wait_seconds":3}`)
						activePoll <- struct{}{}
						<-r.Context().Done()
					case 3:
						checkRequestBody(t, r, `{"leases":[{"attempt_id":"attempt-2","lease_version":4}],
							"ready_model_ids":[],"draining":true,"wait_seconds":3}`)
						io.WriteString(w, `{"assignments":[{"task_id":"task-2","attempt_id":"attempt-2","lease_version":4}]}`)
					default:
						io.Copy(io.Discard, r.Body)
						<-r.Context().Done()
					}
				case "DELETE " + testSessionPath:
					deleted <- struct{}{}
					w.WriteHeader(http.StatusNoContent)
				default:
					unexpectedSessionRequest(t, w, r)
				}
			})
			session := startTestNodeSession(t, node, SessionOptions{
				Capabilities: []string{"whippet.author.external"}, Leases: []Lease{{AttemptID: "attempt-1", Version: 3}},
			})
			event := requireSessionValue(t, session.Events())
			if state := event.State; !event.Wake || state == nil || state.Session.Transport != "long_poll" ||
				len(state.Assignments) != 1 || state.Assignments[0].TaskID != "task-1" {
				t.Fatalf("poll state = %+v", event)
			}
			requireSessionValue(t, activePoll)
			session.UpdateHeartbeat([]Lease{{AttemptID: "attempt-2", Version: 4}}, true)
			event = requireSessionValue(t, session.Events())
			if state := event.State; event.Wake || state == nil || len(state.Assignments) != 1 || state.Assignments[0].TaskID != "task-2" {
				t.Fatalf("updated poll state = %+v", event)
			}
			if err := session.Close(); err != nil {
				t.Fatal(err)
			}
			requireSessionValue(t, deleted)
		})
	}
}

func TestNodeSessionStopsWhenSuperseded(t *testing.T) {
	for _, transport := range []string{"websocket close", "websocket event", "long poll conflict"} {
		t.Run(transport, func(t *testing.T) {
			var opens atomic.Int32
			node := newSessionTestNode(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST " + testNodePath + "/register":
					io.WriteString(w, `{}`)
				case "POST " + testNodePath + "/sessions":
					opens.Add(1)
					openTestSession(t, w, r, "session-1", 1, 6)
				case "GET " + testSessionPath + "/stream":
					if transport == "long poll conflict" {
						w.WriteHeader(http.StatusUpgradeRequired)
						return
					}
					conn := upgradeTestSession(t, w, r)
					if conn == nil {
						return
					}
					defer conn.Close()
					if _, _, err := conn.ReadMessage(); err != nil {
						t.Errorf("read initial heartbeat: %v", err)
						return
					}
					if transport == "websocket event" {
						conn.WriteJSON(map[string]string{"type": "session_superseded"})
					} else {
						conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4009, "session_superseded"), time.Now().Add(time.Second))
					}
				case "POST " + testSessionPath + "/poll":
					w.WriteHeader(http.StatusConflict)
					io.WriteString(w, `{"error":{"code":"session_superseded"}}`)
				default:
					unexpectedSessionRequest(t, w, r)
				}
			})
			session := startTestNodeSession(t, node, SessionOptions{})
			err := session.Wait()
			var fault *APIError
			if !errors.As(err, &fault) || fault.Status != http.StatusConflict || fault.Code != "session_superseded" {
				t.Fatalf("terminal session error = %v", err)
			}
			if _, ok := <-session.Events(); ok || opens.Load() != 1 {
				t.Fatalf("superseded session stayed alive or reopened: %d opens", opens.Load())
			}
		})
	}
}

func TestNodeSessionReconnectsAndReopensExpiredSession(t *testing.T) {
	var opens atomic.Int32
	var upgrades atomic.Int32
	deleted := make(chan struct{}, 1)
	lease := Lease{AttemptID: "attempt-1", Version: 3}
	node := newSessionTestNode(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + testNodePath + "/register":
			io.WriteString(w, `{}`)
		case "POST " + testNodePath + "/sessions":
			open := int(opens.Add(1))
			openTestSession(t, w, r, "session-"+strconv.Itoa(open), open, 6)
		case "GET " + testSessionPath + "/stream":
			conn := upgradeTestSession(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			if _, _, err := conn.ReadMessage(); err != nil {
				t.Errorf("read initial heartbeat: %v", err)
				return
			}
			code := websocket.CloseGoingAway
			if upgrades.Add(1) == 2 {
				code = 4010
			}
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
		case "GET " + testNodePath + "/sessions/session-2/stream":
			conn := upgradeTestSession(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			var beat heartbeatFixture
			if err := conn.ReadJSON(&beat); err != nil || beat.Seq != 1 || !reflect.DeepEqual(beat.Leases, []Lease{lease}) {
				t.Errorf("reopened heartbeat = %+v, %v", beat, err)
				return
			}
			conn.WriteJSON(map[string]any{
				"type": "state", "assignments": []Lease{lease},
				"session": map[string]any{"session_id": "session-2", "epoch": 2},
			})
			conn.ReadMessage()
		case "DELETE " + testNodePath + "/sessions/session-2":
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		default:
			unexpectedSessionRequest(t, w, r)
		}
	})
	session := startTestNodeSession(t, node, SessionOptions{Leases: []Lease{lease}})
	event := requireSessionValue(t, session.Events())
	if state := event.State; state == nil || state.Session.ID != "session-2" || state.Session.Epoch != 2 ||
		len(state.Assignments) != 1 || state.Assignments[0].Lease != lease ||
		opens.Load() != 2 || upgrades.Load() != 2 {
		t.Fatalf("recovered state = %+v, opens = %d, first session upgrades = %d", event, opens.Load(), upgrades.Load())
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	requireSessionValue(t, deleted)
}
