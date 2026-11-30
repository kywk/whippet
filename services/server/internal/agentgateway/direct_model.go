package agentgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// DirectBinding is provisioned on the node. Only the ready model ID is
// advertised to the Gateway; the credential and provider endpoint stay here.
type DirectBinding struct {
	Endpoint      string `json:"endpoint"`
	Model         string `json:"model"`
	CredentialEnv string `json:"credential_env"`
}

type directProvider struct{ endpoint, model, key string }
type DirectModels struct {
	bindings map[string]directProvider
	http     *http.Client
	mu       sync.Mutex
	pending  map[Lease]*directReceipt
}

var errDirect = errors.New("direct model unavailable")

type directReceipt struct {
	requestID, digest, status string
	busy                      bool
}

func NewDirectModels(bindings map[string]DirectBinding, forbiddenSecrets ...string) (*DirectModels, error) {
	m := &DirectModels{bindings: map[string]directProvider{}, pending: map[Lease]*directReceipt{},
		http: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for id, b := range bindings {
		if !ValidID(id) {
			return nil, errDirect
		}
		key := os.Getenv(b.CredentialEnv)
		if _, err := deploymentURL(b.Endpoint); err != nil || key == "" || strings.TrimSpace(b.Model) == "" || slices.Contains(forbiddenSecrets, key) ||
			strings.IndexFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			continue
		}
		m.bindings[id] = directProvider{b.Endpoint, b.Model, key}
	}
	return m, nil
}

func (m *DirectModels) ReadyIDs() []string {
	ids := make([]string, 0, len(m.bindings))
	for id := range m.bindings {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

type reservation struct {
	RequestID string    `json:"request_id"`
	Status    string    `json:"status"`
	Dispatch  *bool     `json:"dispatch"`
	Before    time.Time `json:"dispatch_before"`
}

func (r *directReceipt) reserve(ctx context.Context, n *Node, l Lease) (reservation, error) {
	var out reservation
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(l, "model/reserve"), map[string]any{
		"lease_version": l.Version, "request_id": r.requestID, "request_sha256": r.digest,
	}, &out)
	if err != nil {
		return out, err
	}
	if out.RequestID != r.requestID || out.Dispatch == nil {
		return out, errDirect
	}
	switch out.Status {
	case "reserved":
		if *out.Dispatch && out.Before.IsZero() {
			return out, errDirect
		}
	case "succeeded", "failed", "unknown":
		if *out.Dispatch {
			return out, errDirect
		}
	default:
		return out, errDirect
	}
	return out, nil
}

func (r *directReceipt) settle(ctx context.Context, n *Node, l Lease) error {
	var out struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
	}
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(l, "model/settle"), map[string]any{
		"lease_version": l.Version, "request_id": r.requestID, "status": r.status,
	}, &out)
	if err != nil {
		return err
	}
	if out.RequestID != r.requestID || out.Status != r.status {
		return errDirect
	}
	return nil
}

func definitive(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status >= 400 && api.Status < 500 && api.Status != 408 && api.Status != 429
}

// Leave ambiguous receipts with the controller for reconciliation before finish.
// One model call per lease matches the Manager/Worker callback protocol.
func (m *DirectModels) Model(ctx context.Context, n *Node, l Lease, modelID, requestID string, request json.RawMessage) (json.RawMessage, error) {
	p, ok := m.bindings[modelID]
	var payload map[string]json.RawMessage
	if !ok || !ValidID(requestID) || ctx.Err() != nil || json.Unmarshal(request, &payload) != nil || payload == nil {
		return nil, errDirect
	}
	payload["model"], _ = json.Marshal(p.model)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errDirect
	}
	digest := sha256.Sum256(body)
	r := &directReceipt{requestID: requestID, digest: hex.EncodeToString(digest[:]), busy: true}
	m.mu.Lock()
	if m.pending[l] != nil {
		m.mu.Unlock()
		return nil, errDirect
	}
	m.pending[l] = r
	m.mu.Unlock()
	cleared := false
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		r.busy = false
		if cleared {
			delete(m.pending, l)
		}
	}()

	grant, err := r.reserve(ctx, n, l)
	if err != nil {
		if definitive(err) {
			cleared = true
			return nil, errDirect
		}
		grant, err = r.reserve(ctx, n, l)
		if err != nil {
			return nil, errDirect
		}
	}
	if grant.Status != "reserved" {
		r.status = grant.Status
		return nil, errDirect
	}
	var result json.RawMessage
	r.status = "unknown"
	if *grant.Dispatch {
		result, r.status = m.send(ctx, p, body, grant.Before)
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err = r.settle(cleanup, n, l); err != nil {
		return nil, errDirect
	}
	// A failed/unknown call is terminal for this Whippet model loop. Block any
	// follow-up that might otherwise reissue that operation under a fresh ID.
	if r.status != "succeeded" {
		return nil, errDirect
	}
	cleared = true
	return result, nil
}

func (m *DirectModels) send(ctx context.Context, p directProvider, body []byte, before time.Time) (json.RawMessage, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "failed"
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.key)
	if !time.Now().Before(before) || ctx.Err() != nil {
		return nil, "failed"
	}
	res, err := m.http.Do(req)
	if err != nil {
		return nil, "unknown"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "failed"
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "unknown"
	}
	var decoded any
	var chat struct {
		ID      string
		Model   string
		Choices []struct {
			Message *struct {
				Role      string
				Content   *string
				ToolCalls []struct {
					ID       string
					Type     string
					Function struct {
						Name      string
						Arguments *string
					}
				} `json:"tool_calls"`
			}
			FinishReason string `json:"finish_reason"`
		}
	}
	if len(raw) > limit || json.Unmarshal(raw, &decoded) != nil || credentialEcho(decoded, p.key) || json.Unmarshal(raw, &chat) != nil ||
		chat.ID == "" || chat.Model == "" || len(chat.Choices) != 1 {
		return nil, "failed"
	}
	choice := chat.Choices[0]
	if choice.Message == nil || choice.Message.Role != "assistant" {
		return nil, "failed"
	}
	switch choice.FinishReason {
	case "stop", "length", "content_filter":
	case "tool_calls":
		if len(choice.Message.ToolCalls) == 0 {
			return nil, "failed"
		}
	default:
		return nil, "failed"
	}
	for _, call := range choice.Message.ToolCalls {
		if call.ID == "" || call.Type != "function" || call.Function.Name == "" || call.Function.Arguments == nil {
			return nil, "failed"
		}
	}
	return raw, "succeeded"
}

func credentialEcho(value any, key string) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, key)
	case []any:
		for _, item := range v {
			if credentialEcho(item, key) {
				return true
			}
		}
	case map[string]any:
		for name, item := range v {
			if strings.Contains(name, key) || credentialEcho(item, key) {
				return true
			}
		}
	}
	return false
}

// Reconcile is called only after (or while cancelling) domain execution.
// A recovered reservation can never dispatch another provider call here.
func (m *DirectModels) Reconcile(ctx context.Context, n *Node, l Lease) error {
	m.mu.Lock()
	r := m.pending[l]
	if r == nil {
		m.mu.Unlock()
		return nil
	}
	if r.busy {
		m.mu.Unlock()
		return errDirect
	}
	r.busy = true
	m.mu.Unlock()
	done := false
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		r.busy = false
		if done {
			delete(m.pending, l)
		}
	}()
	if r.status == "" {
		out, err := r.reserve(ctx, n, l)
		if err != nil {
			if definitive(err) {
				done = true
				return nil
			}
			return errDirect
		}
		if out.Status != "reserved" {
			done = true
			return nil
		}
		r.status = "unknown"
	}
	if err := r.settle(ctx, n, l); err != nil {
		// Gateway may have reclaimed an outstanding reservation as unknown.
		// Confirm a terminal receipt before allowing domain cleanup to proceed.
		out, lookupErr := r.reserve(ctx, n, l)
		if lookupErr != nil || out.Status == "reserved" {
			return errDirect
		}
	}
	done = true
	return nil
}
