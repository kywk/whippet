package agentgateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

const (
	sessionSubprotocol  = "corgi.session.v1"
	sessionReadTimeout  = 45 * time.Second
	sessionWriteTimeout = 10 * time.Second
)

func (s *sessionLink) dialSocket(ctx context.Context, id string) (*websocket.Conn, error) {
	endpoint, err := url.Parse(s.node.client.base + s.sessionPath(id) + "/stream")
	if err != nil {
		return nil, errInvalidSession
	}
	if endpoint.Scheme == "https" {
		endpoint.Scheme = "wss"
	} else {
		endpoint.Scheme = "ws"
	}
	dialer := websocket.Dialer{
		Proxy: http.ProxyFromEnvironment, HandshakeTimeout: sessionRequestTimeout,
		Subprotocols: []string{sessionSubprotocol},
	}
	conn, response, err := dialer.DialContext(ctx, endpoint.String(), http.Header{
		"Authorization": {"Bearer " + s.node.client.key},
	})
	if err != nil {
		if response == nil {
			return nil, err
		}
		defer response.Body.Close()
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusConflict, http.StatusNotFound,
			http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return nil, readAPIError(response.StatusCode, response.Header, io.LimitReader(response.Body, 8192))
		default:
			// Proxy rejections such as 400, 403, 426 and 502 leave HTTP available.
			return nil, errUseLongPoll
		}
	}
	if conn.Subprotocol() != sessionSubprotocol {
		conn.Close()
		return nil, errUseLongPoll
	}
	return conn, nil
}

type sessionSocketRead struct {
	state SessionState
	err   error
}

func readSessionSocket(ctx context.Context, conn *websocket.Conn, reads chan<- sessionSocketRead) {
	conn.SetReadLimit(1 << 20)
	refresh := func() error { return conn.SetReadDeadline(time.Now().Add(sessionReadTimeout)) }
	ping := conn.PingHandler()
	conn.SetPingHandler(func(data string) error {
		if err := refresh(); err != nil {
			return err
		}
		return ping(data)
	})
	conn.SetPongHandler(func(string) error { return refresh() })

	for {
		var read sessionSocketRead
		if read.err = refresh(); read.err == nil {
			read.err = conn.ReadJSON(&read.state)
		}
		select {
		case reads <- read:
		case <-ctx.Done():
			return
		}
		if read.err != nil {
			return
		}
	}
}

func (s *sessionLink) socket(ctx context.Context, opened sessionOpened) (bool, error) {
	conn, err := s.dialSocket(ctx, opened.ID)
	if err != nil {
		return false, err
	}
	connCtx, cancel := context.WithCancel(ctx)
	stopOnCancel := context.AfterFunc(ctx, func() { conn.Close() })
	reads := make(chan sessionSocketRead, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		readSessionSocket(connCtx, conn, reads)
	}()
	defer func() {
		stopOnCancel()
		cancel()
		conn.Close()
		<-done
	}()

	var seq int64
	var lastBeat time.Time
	receivedState := false
	timer := time.NewTimer(0)
	defer timer.Stop()
	handleRead := func(read sessionSocketRead) error {
		if read.err != nil {
			return sessionSocketError(read.err)
		}
		previous := s.interval
		accepted, err := s.receive(opened, read.state, "websocket")
		receivedState = receivedState || accepted
		if s.interval != previous && !lastBeat.IsZero() {
			timer.Reset(time.Until(lastBeat.Add(s.interval)))
		}
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return receivedState, ctx.Err()
		case read := <-reads:
			if err := handleRead(read); err != nil {
				return receivedState, err
			}
			continue
		case <-s.changed:
		case <-timer.C:
		}
		seq++
		lastBeat = time.Now()
		conn.SetWriteDeadline(lastBeat.Add(sessionWriteTimeout))
		err := conn.WriteJSON(struct {
			sessionHeartbeat
			Type string `json:"type"`
			Seq  int64  `json:"seq"`
		}{sessionHeartbeat: s.snapshot(), Type: "heartbeat", Seq: seq})
		if err != nil {
			// A close frame can explain a write that failed at the same time.
			select {
			case read := <-reads:
				if closeErr := handleRead(read); closeErr != nil {
					err = closeErr
				}
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
			return receivedState, err
		}
		timer.Reset(time.Until(lastBeat.Add(s.interval)))
	}
}

func sessionSocketError(err error) error {
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) {
		return err
	}
	switch closeErr.Code {
	case 4001:
		return &APIError{Status: http.StatusUnauthorized, Code: "unauthenticated"}
	case 4009:
		return &APIError{Status: http.StatusConflict, Code: "session_superseded"}
	case 4010:
		return &APIError{Status: http.StatusConflict, Code: "session_expired"}
	case 4011:
		return &APIError{Status: http.StatusConflict, Code: "transport_replaced"}
	case 4400:
		return errSocketProtocol
	case websocket.CloseTryAgainLater:
		return &APIError{Status: http.StatusServiceUnavailable, RetryAfter: 5 * time.Second}
	default:
		return err
	}
}
