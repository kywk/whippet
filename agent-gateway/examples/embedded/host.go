package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/whippet/agent-gateway"
	"github.com/whippet/agent-gateway/runtime"
)

const (
	projectID   = "embedded-example"
	workspaceID = "notes"
	ownerID     = "local-owner"
	poolID      = "local"
	capability  = "notes.summarize"
	toolID      = "notes.read"
	modelID     = "assistant"
	localURL    = "http://gateway.local"
	projectPath = "/v1/admin/projects/" + projectID
)

type identityKey struct{}

func hostIdentity(req *http.Request) (gateway.Identity, error) {
	// Only the host supplies this context value after selecting its local
	// authenticated identity. Request headers cannot assert this identity.
	identity, _ := req.Context().Value(identityKey{}).(gateway.Identity)
	return identity, nil
}

func asAdmin(ctx context.Context) context.Context {
	return context.WithValue(ctx, identityKey{}, gateway.Identity{Role: gateway.RolePlatformAdmin})
}

func asOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, identityKey{}, gateway.Identity{
		Role: gateway.RoleProject, ProjectID: projectID, WorkspaceIDs: []string{workspaceID}, UserID: ownerID,
	})
}

// This transport adapts standard HTTP requests to the embedded Gateway handler
// in-process. Managers connecting to a standalone Gateway use network HTTP.
type localTransport struct{ handler http.Handler }

func (t localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	response := httptest.NewRecorder()
	t.handler.ServeHTTP(response, req)
	return response.Result(), nil
}

type host struct {
	dir    string
	local  state
	client *http.Client
}

type modelConfig struct {
	Name       string `json:"name"`
	Endpoint   string `json:"endpoint"`
	Model      string `json:"model"`
	Enabled    bool   `json:"enabled"`
	Credential string `json:"credential"`
}

func (h *host) bootstrap(ctx context.Context, model modelConfig) error {
	admin := asAdmin(ctx)
	if err := h.call(admin, http.MethodGet, projectPath, nil, nil, ""); err != nil {
		var fault *runtime.APIError
		if !errors.As(err, &fault) || fault.Status != http.StatusNotFound {
			return err
		}
		policy := gateway.Policy{
			WorkspaceIDs: []string{workspaceID}, Capabilities: []string{capability}, Tools: []string{toolID},
			ResourcePools: []string{poolID}, ModelIDs: []string{modelID}, MaxConcurrency: 1, ModelRequestBudget: 1000,
		}
		if err := h.call(admin, http.MethodPost, "/v1/admin/projects", map[string]any{
			"id": projectID, "name": "Embedded notes", "background": "The host owns a read-only collection of notes.",
			"limits": policy, "policy": policy,
		}, nil, ""); err != nil {
			return err
		}
	}
	if h.local.ProjectToken == "" {
		if err := h.call(admin, http.MethodPut, projectPath+"/workspaces/"+workspaceID, map[string]any{
			"name": "Notes", "enabled": true,
		}, nil, ""); err != nil {
			return err
		}
		var issued struct {
			Token string `json:"token"`
		}
		if err := h.call(admin, http.MethodPost, projectPath+"/keys", map[string]any{
			"name": "Notes tool adapter", "workspace_ids": []string{workspaceID},
		}, &issued, ""); err != nil {
			return err
		}
		h.local.ProjectToken = issued.Token
		if err := saveState(h.dir, h.local); err != nil {
			return err
		}
	}
	if err := h.call(admin, http.MethodPut, projectPath+"/models/"+modelID, model, nil, ""); err != nil {
		return err
	}
	if h.local.NodeToken != "" {
		return nil
	}
	suffix, err := randomSuffix()
	if err != nil {
		return err
	}
	h.local.NodeID = "embedded-" + suffix
	var issued struct {
		Token string `json:"token"`
	}
	if err := h.call(admin, http.MethodPost, "/v1/admin/nodes", map[string]any{
		"id": h.local.NodeID, "name": "Embedded notes worker", "kind": "worker", "mode": "managed",
		"pool_id": poolID, "capacity": 1, "project_ids": []string{projectID},
	}, &issued, ""); err != nil {
		return err
	}
	h.local.NodeToken = issued.Token
	return saveState(h.dir, h.local)
}

func (h *host) execute(ctx context.Context, idempotencyKey, input string) (err error) {
	node, err := runtime.NewNodeClient(localURL, h.local.NodeID, h.local.NodeToken, h.client)
	if err != nil {
		return err
	}
	worker, err := runtime.NewChatWorker(node, []runtime.ToolDefinition{{
		ID: toolID, Name: "read_note", Description: "Read the welcome note by ID",
		Parameters: json.RawMessage(`{"type":"object","properties":{"note_id":{"type":"string","enum":["welcome"]}},"required":["note_id"],"additionalProperties":false}`),
	}}, h.readNote, h.storeResult)
	if err != nil {
		return err
	}
	manager, err := runtime.NewManager(node, worker, runtime.ManagerConfig{
		Capacity: 1, Capabilities: []string{capability}, ReadyModelIDs: []string{modelID}, OnControlError: func(err error) { log.Print(err) },
	})
	if err != nil {
		return err
	}
	var submitted struct {
		TaskID string `json:"task_id"`
	}
	if err := h.call(asOwner(ctx), http.MethodPost, "/v1/tasks", map[string]any{
		"workspace_id": workspaceID, "capability": capability, "input": map[string]string{"task": input},
		"idempotency_key": idempotencyKey, "tools": []string{toolID}, "model_id": modelID, "model_requests": 2,
	}, &submitted, ""); err != nil {
		return err
	}
	workerCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	var workerErr error
	go func() {
		workerErr = manager.Run(workerCtx)
		close(stopped)
	}()
	defer func() {
		stop()
		<-stopped
		err = errors.Join(err, workerErr)
	}()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	for {
		view, err := h.getTask(ctx, submitted.TaskID)
		if err != nil {
			return err
		}
		switch view.Status {
		case "succeeded", "failed", "cancelled", "waiting_input":
			if err := h.print(view); err != nil {
				return err
			}
			if view.Status != "succeeded" {
				return fmt.Errorf("task %s ended in %s", view.ID, view.Status)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopped:
			return errors.New("node stopped before the task finished")
		case <-poll.C:
		}
	}
}

func (h *host) readNote(ctx context.Context, grant runtime.ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	if grant.ProjectID != projectID || grant.WorkspaceID != workspaceID || grant.UserID != ownerID || grant.ToolID != toolID {
		return nil, errors.New("note access denied")
	}
	var input map[string]string
	if json.Unmarshal(arguments, &input) != nil || len(input) != 1 || input["note_id"] != "welcome" {
		return nil, errors.New("note access denied")
	}
	var consumed runtime.ToolGrant
	path := "/v1/tool-grants/" + url.PathEscape(grant.ID) + "/consume"
	if err := h.call(ctx, http.MethodPost, path, map[string]json.RawMessage{"arguments": arguments}, &consumed, h.local.ProjectToken); err != nil {
		return nil, err
	}
	if consumed.ID != grant.ID || consumed.ToolID != toolID || consumed.AttemptID != grant.AttemptID || consumed.TaskID != grant.TaskID ||
		consumed.ProjectID != projectID || consumed.WorkspaceID != workspaceID || consumed.UserID != ownerID {
		return nil, errors.New("consumed grant does not authorize this note")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"text": "The notes stay in the host's local collection."})
}

func (h *host) storeResult(ctx context.Context, a runtime.Assignment, text string) (string, error) {
	if a.ProjectID != projectID || a.WorkspaceID != workspaceID || a.UserID != ownerID {
		return "", errors.New("result access denied")
	}
	ref := "result-" + a.AttemptID
	if !filepath.IsLocal(ref) || filepath.Base(ref) != ref {
		return "", errors.New("invalid result reference")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return ref, writePrivateFile(h.dir, ref, []byte(text))
}

func (h *host) getTask(ctx context.Context, id string) (gateway.Task, error) {
	var view gateway.Task
	err := h.call(asOwner(ctx), http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, &view, "")
	return view, err
}

func (h *host) print(view gateway.Task) error {
	var text string
	if ref := view.ResultRef; ref != "" {
		if !strings.HasPrefix(ref, "result-") || !filepath.IsLocal(ref) || filepath.Base(ref) != ref {
			return errors.New("invalid result reference")
		}
		output, err := os.ReadFile(filepath.Join(h.dir, ref))
		if err != nil {
			return err
		}
		text = string(output)
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		gateway.Task
		Output string `json:"output,omitempty"`
	}{view, text})
}

func (h *host) call(ctx context.Context, method, path string, body, result any, projectToken string) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, localURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if projectToken != "" {
		req.Header.Set("Authorization", "Bearer "+projectToken)
		req.Header.Set("X-Gateway-User-ID", ownerID)
	}
	response, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	decoder := json.NewDecoder(response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var fault struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = decoder.Decode(&fault)
		return fmt.Errorf("%s %s: %w", method, path, &runtime.APIError{Status: response.StatusCode, Code: fault.Error.Code})
	}
	if result != nil {
		return decoder.Decode(result)
	}
	return nil
}
