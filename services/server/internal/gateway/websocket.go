package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/whippet/whippet/services/server/internal/server"
)

type Gateway struct {
	Engine *server.Engine
	Log    *slog.Logger
}

type peer struct {
	conn   *websocket.Conn
	writer sync.Mutex
}

func (p *peer) Send(m server.Envelope) error {
	p.writer.Lock()
	defer p.writer.Unlock()
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	// x/net/websocket.JSON.Receive decodes one frame, not a fragmented message.
	// Gorilla's uncompressed server WriteMessage fast path sends one complete frame,
	// independent of the 4096-byte write buffer and without reducing script limits.
	p.conn.EnableWriteCompression(false)
	return p.conn.WriteMessage(websocket.TextMessage, data)
}

func (p *peer) Close() error { return p.conn.Close() }

func (p *peer) ClosePolicy(reason string) {
	_ = p.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason), time.Now().Add(time.Second))
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{
		ReadBufferSize: 4096, WriteBufferSize: 4096,
		Error: func(w http.ResponseWriter, _ *http.Request, status int, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "websocket_upgrade_failed", "message": "valid WebSocket upgrade required"}})
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(256 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello server.Envelope
	if err := conn.ReadJSON(&hello); err != nil {
		return
	}
	var payload struct {
		Capacity      int             `json:"capacity"`
		AuthorIntent  bool            `json:"authorIntent"`
		GatewayAuthor bool            `json:"agentGateway"`
		Admin         json.RawMessage `json:"admin"`
		Team          json.RawMessage `json:"team"`
	}
	if server.ValidateEnvelope(hello) != nil || hello.Type != "hello" || json.Unmarshal(hello.Payload, &payload) != nil {
		g.reject(conn, "invalid hello")
		return
	}
	caps, err := server.ParseSiteAIManagerCapabilities(payload.Admin)
	if err != nil {
		if len(payload.Team) != 0 {
			g.reject(conn, server.TeamManagerCloseReason(err))
			return
		}
		g.reject(conn, "invalid hello")
		return
	}
	operations, err := server.ParseTeamManagerSupport(r.Context(), payload.Team, hello.Payload, caps, r.TLS != nil)
	if err != nil {
		g.reject(conn, server.TeamManagerCloseReason(err))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	session, err := g.Engine.AttachAuthenticatedManager(ctx, hello.ManagerID, payload.Capacity, &peer{conn: conn}, caps, r.TLS != nil, payload.AuthorIntent, operations, payload.GatewayAuthor)
	cancel()
	if err != nil {
		g.Log.Warn("manager hello rejected", "managerId", hello.ManagerID, "error", err)
		if len(operations) > 0 {
			g.reject(conn, server.TeamManagerCloseReason(err))
			return
		}
		g.reject(conn, "manager hello rejected")
		return
	}
	defer g.Engine.Detach(session)
	g.Log.Info("manager connected", "managerId", hello.ManagerID, "capacity", payload.Capacity)
	// Ordinary control frames retain their ordering. An intent decision must
	// still reach its waiter when another handler is waiting for a database lock.
	messages := make(chan server.Envelope, 64)
	workCtx, stop := context.WithCancel(r.Context())
	defer stop()
	defer close(messages)
	go func() {
		for m := range messages {
			if workCtx.Err() != nil {
				return
			}
			ctx, cancel := context.WithTimeout(workCtx, 10*time.Second)
			err := g.Engine.Handle(ctx, session, m)
			cancel()
			if err != nil {
				g.Log.Warn("manager message rejected", "managerId", hello.ManagerID, "type", m.Type, "error", err)
				reason := "manager message rejected"
				if len(operations) > 0 {
					reason = server.TeamManagerCloseReason(err)
				}
				g.reject(conn, reason)
				_ = conn.Close()
				return
			}
		}
	}()
	for {
		// Application heartbeats must arrive within 60 seconds, including idle periods.
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		var m server.Envelope
		if err := conn.ReadJSON(&m); err != nil {
			g.Log.Info("manager disconnected", "managerId", hello.ManagerID)
			return
		}
		if m.Type == "agent.intent_result" {
			if err := g.Engine.HandleIntentResult(session, m); err != nil {
				g.reject(conn, "invalid intent result")
				return
			}
			continue
		}
		select {
		case messages <- m:
		default:
			g.reject(conn, "manager control queue full")
			return
		}
	}
}

func (g *Gateway) reject(conn *websocket.Conn, message string) {
	// WriteControl can run concurrently with the Engine's single data writer.
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, message), time.Now().Add(time.Second))
}
