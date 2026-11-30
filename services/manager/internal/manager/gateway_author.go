package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const gatewayFrameLimit = 1 << 20

type gatewayWorkerChannel struct {
	ctx     context.Context
	cfg     Config
	r       record
	input   io.Writer
	client  *http.Client
	mu      sync.Mutex
	pending bool
}

type gatewayWorkerRequest struct {
	Kind      string          `json:"kind"`
	AttemptID string          `json:"attemptId"`
	RequestID string          `json:"requestId"`
	Request   json.RawMessage `json:"request,omitempty"`
	Name      string          `json:"name,omitempty"`
	Digest    string          `json:"digest,omitempty"`
}

func (c *gatewayWorkerChannel) handle(line string) bool {
	if !c.r.Gateway || c.r.Kind == "run" {
		return false
	}
	var frame gatewayWorkerRequest
	if json.Unmarshal([]byte(line), &frame) != nil {
		return false
	}
	operation := "model"
	timeout := 75 * time.Second
	switch frame.Kind {
	case "gateway_model_request":
		if !exactWorkspaceObject([]byte(line), "kind", "attemptId", "requestId", "request") {
			return true
		}
	case "gateway_tool_request":
		if !exactWorkspaceObject([]byte(line), "kind", "attemptId", "requestId", "name", "digest") {
			return true
		}
		operation, timeout = "tool-grant", 8*time.Second
	default:
		return false
	}
	if len(line)+1 > gatewayFrameLimit || !uuidPattern.MatchString(frame.RequestID) || frame.AttemptID != c.r.AttemptID || c.ctx.Err() != nil {
		return true
	}
	c.mu.Lock()
	if c.pending {
		c.mu.Unlock()
		return true
	}
	c.pending = true
	c.mu.Unlock()
	go func() {
		var result json.RawMessage
		ctx, cancel := context.WithTimeout(c.ctx, timeout)
		result = c.request(ctx, operation, frame)
		cancel()
		c.mu.Lock()
		c.pending = false
		c.mu.Unlock()
		if c.ctx.Err() == nil {
			c.reply(frame.RequestID, result)
		}
	}()
	return true
}

func (c *gatewayWorkerChannel) request(ctx context.Context, operation string, frame gatewayWorkerRequest) json.RawMessage {
	body, err := json.Marshal(struct {
		RequestID string          `json:"requestId"`
		Request   json.RawMessage `json:"request,omitempty"`
		Name      string          `json:"name,omitempty"`
		Digest    string          `json:"digest,omitempty"`
	}{frame.RequestID, frame.Request, frame.Name, frame.Digest})
	if err != nil || !strings.HasPrefix(c.cfg.ServerURL, "https://") {
		return nil
	}
	endpoint := c.cfg.ServerURL + "/api/manager/runs/" + c.r.RunID + "/attempts/" + c.r.AttemptID + "/agent-gateway/" + operation
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	client := *c.client
	client.Timeout = 0 // The attempt and operation deadlines bound this request.
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, gatewayFrameLimit+1))
	if err != nil || len(raw) > gatewayFrameLimit || !json.Valid(raw) {
		return nil
	}
	return raw
}

func (c *gatewayWorkerChannel) reply(id string, result json.RawMessage) {
	frame := struct {
		Kind      string          `json:"kind"`
		RequestID string          `json:"requestId"`
		AttemptID string          `json:"attemptId"`
		Result    json.RawMessage `json:"result,omitempty"`
	}{"gateway_response", id, c.r.AttemptID, result}
	raw, err := json.Marshal(frame)
	if err == nil && len(raw)+1 > gatewayFrameLimit {
		frame.Result = nil
		raw, err = json.Marshal(frame)
	}
	if err == nil {
		_, _ = c.input.Write(append(raw, '\n'))
	}
}
