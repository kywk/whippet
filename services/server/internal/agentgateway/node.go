package agentgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

type Node struct {
	client *Client
	prefix string
}

func NewNode(base, nodeID, nodeToken string) (*Node, error) {
	if !ValidID(nodeID) {
		return nil, &APIError{Status: 400, Code: "invalid_node_id"}
	}
	client, err := New(base, nodeToken)
	if err != nil {
		return nil, err
	}
	client.http.Timeout = 80 * time.Second
	return &Node{client, "/nodes/" + url.PathEscape(nodeID)}, nil
}

type Lease struct {
	AttemptID string `json:"attempt_id"`
	Version   int64  `json:"lease_version"`
}

type Assignment struct {
	AgentID string `json:"agent_id"`
	Lease
	TaskID             string          `json:"task_id"`
	ProjectID          string          `json:"project_id"`
	WorkspaceID        string          `json:"workspace_id"`
	UserID             string          `json:"user_id"`
	Capability         string          `json:"capability"`
	Input              json.RawMessage `json:"input"`
	ExpiresAt          time.Time       `json:"expires_at"`
	ModelID            string          `json:"model_id"`
	ModelRequests      int64           `json:"model_requests,omitempty"`
	ModelRoute         string          `json:"model_route"`
	CancelRequested    bool            `json:"cancel_requested"`
	Reason             string          `json:"reason_code,omitempty"`
	Harness            string          `json:"harness,omitempty"`
	DomainInstructions string          `json:"domain_instructions,omitempty"`
	Skills             []string        `json:"skills,omitempty"`
	Tools              []string        `json:"tools"`
	AgentResources     json.RawMessage `json:"agent_resources,omitempty"`
}

type Heartbeat struct {
	Agent struct {
		ID             string `json:"node_id"`
		Kind           string `json:"kind"`
		Route          string `json:"model_route"`
		Status         string `json:"status"`
		AvailableSlots int    `json:"available_slots"`
	} `json:"agent"`
	Assignments     []Assignment `json:"assignments"`
	IntervalSeconds int          `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds int          `json:"lease_ttl_seconds"`
}

type WorkerPool struct {
	PoolID     string `json:"pool_id"`
	ProviderID string `json:"provider_id"`
	Model      string `json:"model"`
	Capacity   int    `json:"capacity"`
}

func (n *Node) Register(ctx context.Context, options SessionOptions) (Heartbeat, error) {
	var out Heartbeat
	_, err := n.client.request(ctx, "", http.MethodPost, n.prefix+"/register", struct {
		Capabilities   []string              `json:"capabilities"`
		ReadyModelIDs  []string              `json:"ready_model_ids"`
		Draining       bool                  `json:"draining"`
		Kind           string                `json:"kind,omitempty"`
		ModelRoute     string                `json:"model_route,omitempty"`
		AgentResources *ResourceCapabilities `json:"agent_resource_capabilities,omitempty"`
		WorkerPools    []WorkerPool          `json:"worker_pools,omitempty"`
	}{
		Capabilities: append([]string{}, options.Capabilities...), ReadyModelIDs: append([]string{}, options.ReadyModelIDs...),
		Draining: options.Draining, Kind: options.Kind, ModelRoute: options.ModelRoute, AgentResources: options.AgentResources, WorkerPools: options.WorkerPools,
	}, &out)
	if err == nil && options.Kind != "" && (out.Agent.Kind != options.Kind || out.Agent.Route != options.ModelRoute) {
		err = errInvalidSession
	}
	return out, err
}

func (n *Node) Claim(ctx context.Context, requestID string) (*Assignment, error) {
	return n.ClaimTask(ctx, requestID, "")
}

func (n *Node) ClaimTask(ctx context.Context, requestID, taskID string) (*Assignment, error) {
	var out struct {
		Assignment *Assignment `json:"assignment"`
	}
	_, err := n.client.request(ctx, "", http.MethodPost, n.prefix+"/claim", struct {
		RequestID string `json:"request_id"`
		TaskID    string `json:"task_id,omitempty"`
	}{requestID, taskID}, &out)
	return out.Assignment, err
}

func (n *Node) attemptPath(lease Lease, operation string) string {
	return n.prefix + "/attempts/" + url.PathEscape(lease.AttemptID) + "/" + operation
}

func (n *Node) Grant(ctx context.Context, lease Lease, callID, tool string, args json.RawMessage) (ToolGrant, error) {
	var out ToolGrant
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(lease, "tool-grants"), map[string]any{
		"lease_version": lease.Version, "call_id": callID, "tool_id": tool, "arguments": args,
	}, &out)
	return out, err
}

func (n *Node) Model(ctx context.Context, lease Lease, requestID string, request json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(lease, "model"), map[string]any{
		"lease_version": lease.Version, "request_id": requestID, "request": request,
	}, &out)
	return out, err
}

func (n *Node) Finish(ctx context.Context, lease Lease, status, resultRef string) (Task, error) {
	var out Task
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(lease, "finish"), map[string]any{
		"lease_version": lease.Version, "status": status, "result_ref": resultRef, "reclaimed": true,
	}, &out)
	return out, err
}
