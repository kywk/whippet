package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Model struct {
	ID                   string `json:"id"`
	ProjectID            string `json:"project_id"`
	Name                 string `json:"name"`
	Endpoint             string `json:"endpoint"`
	Model                string `json:"model"`
	Enabled              bool   `json:"enabled"`
	CredentialConfigured bool   `json:"credential_configured"`
	Version              int64  `json:"version"`
}

const modelFields = `id,project_id,name,endpoint,model,enabled,credential IS NOT NULL,version`

func scanModel(row scanner) (Model, error) {
	var m Model
	err := row.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Endpoint, &m.Model, &m.Enabled,
		&m.CredentialConfigured, &m.Version)
	return m, missing(err)
}

func listModels(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+modelFields+" FROM gateway_models WHERE project_id=$1 ORDER BY id", p.ID)
	if err != nil {
		return reply{}, err
	}
	models, err := collect(rows, scanModel)
	return respond(200, map[string][]Model{"models": models}), err
}

func putModel(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("model_id")
	var body struct {
		Name       string  `json:"name"`
		Endpoint   string  `json:"endpoint"`
		Model      string  `json:"model"`
		Enabled    *bool   `json:"enabled"`
		Credential *string `json:"credential"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	u, err := url.Parse(body.Endpoint)
	if err != nil || !validID(id) || !validLabel(body.Name, 256) || !validLabel(body.Model, 256) ||
		len(body.Endpoint) > 2048 || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		u.RawQuery != "" || u.ForceQuery || (u.Scheme != "https" && u.Scheme != "http") || body.Enabled == nil {
		return reply{}, invalid("Invalid model id, name, endpoint, provider model or enabled state")
	}
	var encrypted []byte
	replaceCredential := body.Credential != nil
	if replaceCredential && *body.Credential != "" {
		if len(*body.Credential) > 8192 || strings.ContainsAny(*body.Credential, " \t\r\n\x00") {
			return reply{}, invalid("Invalid model credential")
		}
		encrypted, err = op.gateway.sealCredential(p.ID, id, *body.Credential)
		if err != nil {
			return reply{}, err
		}
	}
	m, err := scanModel(op.row(`INSERT INTO gateway_models (id,project_id,name,endpoint,model,enabled,credential,version)
		VALUES ($1,$2,$3,$4,$5,$6,$7,1) ON CONFLICT (project_id,id) DO UPDATE SET
			name=excluded.name,endpoint=excluded.endpoint,model=excluded.model,enabled=excluded.enabled,
			credential=CASE WHEN $8 THEN excluded.credential ELSE gateway_models.credential END,
			version=gateway_models.version+1 RETURNING `+modelFields,
		id, p.ID, body.Name, body.Endpoint, body.Model, *body.Enabled, encrypted, replaceCredential))
	if err != nil {
		return reply{}, err
	}
	return respond(200, m), op.expire()
}

func (g *Gateway) sealCredential(project, id, credential string) ([]byte, error) {
	nonce := make([]byte, g.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.cipher.Seal(nonce, nonce, []byte(credential), []byte(project+"\x00"+id)), nil
}

func (g *Gateway) openCredential(project, id string, encrypted []byte) (string, error) {
	size := g.cipher.NonceSize()
	if len(encrypted) < size {
		return "", errors.New("stored model credential is invalid")
	}
	plain, err := g.cipher.Open(nil, encrypted[:size], encrypted[size:], []byte(project+"\x00"+id))
	return string(plain), err
}

func (op *operation) readyModelVersion(project, id string) (int64, error) {
	if id == "" {
		return 0, nil
	}
	var version int64
	err := op.row(`SELECT version FROM gateway_models WHERE project_id=$1 AND id=$2
		AND enabled AND credential IS NOT NULL`, project, id).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

var (
	errModelPending  = &apiError{409, "model_request_pending", "Model request has already been sent"}
	errModelProvider = &apiError{502, "model_provider_failed", "Model provider request failed"}
)

type modelCall struct {
	Version   int64           `json:"lease_version"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
}

type modelDispatch struct {
	endpoint   string
	credential string
	body       []byte
}

func (g *Gateway) handleModel(w http.ResponseWriter, r *http.Request) {
	var call modelCall
	var dispatch *modelDispatch
	out, err := g.execute(r, roleNode, "model.request", func(op *operation) (reply, error) {
		if err := decode(r, &call, false); err != nil {
			return reply{}, err
		}
		var out reply
		var err error
		out, dispatch, err = op.prepareModel(call)
		return out, err
	})
	if err == nil && dispatch != nil {
		response, succeeded := g.invokeModel(r.Context(), dispatch)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		out, err = g.execute(r.Clone(ctx), roleNode, "model.result", func(op *operation) (reply, error) {
			a, t, err := op.ownedAttempt(call.Version)
			if err != nil {
				return reply{}, err
			}
			if err := op.runningAttempt(a, t); err != nil {
				return reply{}, err
			}
			status := "failed"
			if succeeded {
				status = "succeeded"
			}
			if _, err := op.exec(`UPDATE gateway_model_calls SET status=$3,response=$4
				WHERE attempt_id=$1 AND request_id=$2`, a.ID, call.RequestID, status, []byte(response)); err != nil {
				return reply{}, err
			}
			op.event.Outcome = status
			if !succeeded {
				return respond(errModelProvider.status, map[string]*apiError{"error": errModelProvider}), nil
			}
			return respond(200, response), nil
		})
	}
	if err != nil {
		var fault *apiError
		if !errors.As(err, &fault) {
			log.Printf("gateway: model operation failed (%T)", err)
			fault = errInternal
		}
		writeError(w, fault)
		return
	}
	writeReply(w, out)
}

func (op *operation) prepareModel(call modelCall) (reply, *modelDispatch, error) {
	if !validID(call.RequestID) || call.Version <= 0 {
		return reply{}, nil, invalid("Invalid model request id or lease version")
	}
	a, t, err := op.ownedAttempt(call.Version)
	if err != nil {
		return reply{}, nil, err
	}
	if err := op.runningAttempt(a, t); err != nil {
		return reply{}, nil, err
	}
	if t.ModelID == "" {
		return reply{}, nil, errPolicy
	}
	input, err := canonicalJSON(call.Request)
	if err != nil {
		return reply{}, nil, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(input, &payload); err != nil || payload == nil {
		return reply{}, nil, invalid("Expected a Chat Completions request object")
	}
	if err := validateChatRequest(payload); err != nil {
		return reply{}, nil, err
	}
	hash := jsonHash(input)
	var storedHash, response []byte
	var status string
	err = op.row(`SELECT request_hash,status,response FROM gateway_model_calls WHERE attempt_id=$1 AND request_id=$2`,
		a.ID, call.RequestID).Scan(&storedHash, &status, &response)
	if err == nil {
		if !bytes.Equal(hash, storedHash) {
			return reply{}, nil, errConflict
		}
		switch status {
		case "succeeded":
			return respond(200, json.RawMessage(response)), nil, nil
		case "failed":
			return reply{}, nil, errModelProvider
		default:
			return reply{}, nil, errModelPending
		}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, nil, err
	}
	if a.Used >= a.Reserved {
		return reply{}, nil, errBudget
	}
	// A lower policy ceiling applies to new provider requests, even when an
	// attempt reserved a larger allowance before the policy change.
	p, err := op.project(t.ProjectID)
	if err != nil {
		return reply{}, nil, err
	}
	var activeUsage int64
	if err := op.row(`SELECT COALESCE(sum(a.model_used),0) FROM gateway_attempts a
		JOIN gateway_tasks t ON t.id=a.task_id WHERE t.project_id=$1 AND a.reclaimed_at IS NULL`,
		p.ID).Scan(&activeUsage); err != nil {
		return reply{}, nil, err
	}
	if activeUsage >= p.Policy.ModelRequestBudget-p.ModelRequestsUsed {
		return reply{}, nil, errBudget
	}
	var dispatch modelDispatch
	var model string
	var encrypted []byte
	if err := op.row(`SELECT endpoint,model,credential FROM gateway_models
		WHERE project_id=$1 AND id=$2 AND enabled AND version=$3`,
		t.ProjectID, t.ModelID, a.ModelVersion).Scan(&dispatch.endpoint, &model, &encrypted); err != nil {
		return reply{}, nil, missing(err)
	}
	dispatch.credential, err = op.gateway.openCredential(t.ProjectID, t.ModelID, encrypted)
	if err != nil {
		return reply{}, nil, err
	}
	payload["model"], _ = json.Marshal(model)
	dispatch.body, _ = json.Marshal(payload)
	if _, err := op.exec(`INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
		VALUES ($1,$2,$3,'pending')`, a.ID, call.RequestID, hash); err != nil {
		return reply{}, nil, err
	}
	if _, err := op.exec("UPDATE gateway_attempts SET model_used=model_used+1 WHERE id=$1", a.ID); err != nil {
		return reply{}, nil, err
	}
	return reply{}, &dispatch, nil
}

func validateChatRequest(payload map[string]json.RawMessage) error {
	var messages []json.RawMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil || len(messages) == 0 {
		return invalid("Chat Completions messages are required")
	}
	for _, field := range []string{"stream", "store"} {
		if raw := payload[field]; raw != nil && !bytes.Equal(raw, []byte("false")) {
			return invalid("Model requests must be non-streaming and cannot request provider storage")
		}
	}
	if raw := payload["n"]; raw != nil && !bytes.Equal(raw, []byte("1")) {
		return invalid("Model requests can ask for one completion")
	}
	if raw := payload["tools"]; raw != nil {
		var tools []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &tools); err != nil {
			return invalid("Invalid model tools")
		}
		for _, tool := range tools {
			if tool.Type != "function" {
				return invalid("Model tools must be function declarations")
			}
		}
	}
	return nil
}

func (g *Gateway) invokeModel(ctx context.Context, dispatch *modelDispatch) (json.RawMessage, bool) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, dispatch.endpoint, bytes.NewReader(dispatch.body))
	if err != nil {
		return nil, false
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+dispatch.credential)
	resp, err := g.modelHTTP.Do(r)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	body = bytes.TrimSpace(body)
	if err != nil || resp.StatusCode != http.StatusOK || len(body) == 0 || len(body) > limit ||
		body[0] != '{' || !json.Valid(body) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil || echoesCredential(value, dispatch.credential) {
		return nil, false
	}
	return body, true
}

func echoesCredential(value any, secret string) bool {
	switch v := value.(type) {
	case string:
		return v == secret || strings.Contains(v, "Bearer "+secret) ||
			(len(secret) >= 16 && strings.Contains(v, secret))
	case []any:
		for _, item := range v {
			if echoesCredential(item, secret) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if echoesCredential(key, secret) || echoesCredential(item, secret) {
				return true
			}
		}
	}
	return false
}
