package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/agent-gateway/runtime"
)

type config struct {
	GatewayURL    string                   `json:"gateway_url"`
	NodeID        string                   `json:"node_id"`
	Capacity      int                      `json:"capacity"`
	Capabilities  []string                 `json:"capabilities"`
	ReadyModelIDs []string                 `json:"ready_model_ids"`
	Tools         []runtime.ToolDefinition `json:"tools"`
	Projects      map[string]project       `json:"projects"`
}

type project struct {
	ResultURL string            `json:"result_url"`
	ToolURLs  map[string]string `json:"tool_urls"`
	TokenEnv  string            `json:"token_env"`
}

func main() {
	path := flag.String("config", "node.json", "path to deployment-owned node configuration")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("decode node configuration: %w", err)
	}
	for id, p := range cfg.Projects {
		if !callbackURL(p.ResultURL) {
			return fmt.Errorf("invalid result callback for project %q", id)
		}
		for _, endpoint := range p.ToolURLs {
			if !callbackURL(endpoint) {
				return fmt.Errorf("invalid tool callback for project %q", id)
			}
		}
	}
	node, err := runtime.NewNodeClient(cfg.GatewayURL, cfg.NodeID, os.Getenv("GATEWAY_NODE_TOKEN"), nil)
	if err != nil {
		return err
	}
	domain := domainCallbacks{projects: cfg.Projects, client: http.Client{
		Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	worker, err := runtime.NewChatWorker(node, cfg.Tools, domain.execute, domain.store)
	if err != nil {
		return err
	}
	manager, err := runtime.NewManager(node, worker, runtime.ManagerConfig{
		Capacity: cfg.Capacity, Capabilities: cfg.Capabilities, ReadyModelIDs: cfg.ReadyModelIDs,
		OnControlError: func(err error) { log.Print(err) },
	})
	if err != nil {
		return err
	}
	return manager.Run(ctx)
}

func callbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

type domainCallbacks struct {
	client   http.Client
	projects map[string]project
}

func (d *domainCallbacks) execute(ctx context.Context, grant runtime.ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	p := d.projects[grant.ProjectID]
	return d.post(ctx, p.ToolURLs[grant.ToolID], p.TokenEnv, struct {
		Grant     runtime.ToolGrant `json:"grant"`
		Arguments json.RawMessage   `json:"arguments"`
	}{grant, arguments})
}

func (d *domainCallbacks) store(ctx context.Context, a runtime.Assignment, text string) (string, error) {
	p := d.projects[a.ProjectID]
	data, err := d.post(ctx, p.ResultURL, p.TokenEnv, map[string]string{
		"project_id": a.ProjectID, "workspace_id": a.WorkspaceID, "user_id": a.UserID,
		"task_id": a.TaskID, "attempt_id": a.AttemptID, "output": text,
	})
	if err != nil {
		return "", err
	}
	var output struct {
		ResultRef string `json:"result_ref"`
	}
	if json.Unmarshal(data, &output) != nil || output.ResultRef == "" {
		return "", errors.New("invalid result callback response")
	}
	return output.ResultRef, nil
}

func (d *domainCallbacks) post(ctx context.Context, endpoint, tokenEnv string, payload any) (json.RawMessage, error) {
	if endpoint == "" {
		return nil, errors.New("domain callback is not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("could not prepare domain callback")
	}
	req.Header.Set("Content-Type", "application/json")
	if tokenEnv != "" {
		token := os.Getenv(tokenEnv)
		if token == "" {
			return nil, errors.New("domain callback credential is missing")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("domain callback failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("domain callback returned HTTP %d", resp.StatusCode)
	}
	const maxSize = 1 << 20
	output, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(output) > maxSize || !json.Valid(output) {
		return nil, errors.New("invalid domain callback response")
	}
	return output, nil
}
