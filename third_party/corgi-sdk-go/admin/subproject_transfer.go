package admin

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

type SubprojectTransferPreview struct {
	Targets              []string `json:"targets"`
	Epoch                int64    `json:"epoch"`
	Revision             int64    `json:"revision"`
	RunningTasks         int      `json:"runningTasks"`
	Requirements         int      `json:"requirements"`
	CanAcceptImmediately []string `json:"canAcceptImmediately"`
}

type SubprojectTransferRequest struct {
	TargetWorkspaceID string `json:"targetWorkspaceId"`
	Reason            string `json:"reason"`
	Epoch             int64  `json:"epoch"`
	Revision          int64  `json:"revision"`
	AcceptImmediately bool   `json:"acceptImmediately"`
	IdempotencyKey    string `json:"-"`
}

func (r SubprojectTransferRequest) idempotencyKey() string { return r.IdempotencyKey }

type SubprojectTransferDecision struct {
	Epoch    int64  `json:"epoch"`
	Revision int64  `json:"revision"`
	Reason   string `json:"reason"`
}

// SubprojectTransfer retains the child epoch and revision at request time.
type SubprojectTransfer struct {
	TransferID        string `json:"transferId"`
	ProjectID         string `json:"projectId"`
	SourceWorkspaceID string `json:"sourceWorkspaceId"`
	TargetWorkspaceID string `json:"targetWorkspaceId"`
	Status            string `json:"status"`
	Epoch             int64  `json:"epoch"`
	Revision          int64  `json:"revision"`
	Reason            string `json:"reason"`
	DecisionReason    string `json:"decisionReason"`
	RunningTasks      int    `json:"runningTasks"`
	Requirements      int    `json:"requirements"`
}

type SubprojectTransferList struct {
	Transfers []SubprojectTransfer `json:"transfers"`
}

func (c *Client) ListSubprojectTransfers(ctx context.Context, workspace string) (*SubprojectTransferList, error) {
	return workspaceCall[SubprojectTransferList](ctx, c, "GET", nil, nil, workspace, "transfers")
}

func (c *Client) PreviewSubprojectTransfer(ctx context.Context, workspace, child string) (*SubprojectTransferPreview, error) {
	return workspaceCall[SubprojectTransferPreview](ctx, c, "GET", nil, nil, workspace, "projects", child, "transfers")
}

func validTransfer(epoch, revision int64, reason string) bool {
	return epoch > 0 && revision > 0 && strings.TrimSpace(reason) != "" && utf8.ValidString(reason) && utf8.RuneCountInString(reason) <= 500
}

func (c *Client) RequestSubprojectTransfer(ctx context.Context, workspace, child string, req SubprojectTransferRequest) (*SubprojectTransfer, error) {
	key := req.IdempotencyKey
	if !validTransfer(req.Epoch, req.Revision, req.Reason) || strings.TrimSpace(req.TargetWorkspaceID) == "" || strings.TrimSpace(key) == "" || !utf8.ValidString(key) || strings.ContainsAny(key, "\x00\r\n") {
		return nil, errors.New("corgi/admin: invalid subproject transfer request")
	}
	return workspaceCall[SubprojectTransfer](ctx, c, "POST", req, nil, workspace, "projects", child, "transfers")
}

func (c *Client) AcceptSubprojectTransfer(ctx context.Context, workspace, id string, req SubprojectTransferDecision) (*SubprojectTransfer, error) {
	return c.decideTransfer(ctx, workspace, id, "accept", req)
}
func (c *Client) RejectSubprojectTransfer(ctx context.Context, workspace, id string, req SubprojectTransferDecision) (*SubprojectTransfer, error) {
	return c.decideTransfer(ctx, workspace, id, "reject", req)
}
func (c *Client) CancelSubprojectTransfer(ctx context.Context, workspace, id string, req SubprojectTransferDecision) (*SubprojectTransfer, error) {
	return c.decideTransfer(ctx, workspace, id, "cancel", req)
}
func (c *Client) decideTransfer(ctx context.Context, workspace, id, action string, req SubprojectTransferDecision) (*SubprojectTransfer, error) {
	if !validTransfer(req.Epoch, req.Revision, req.Reason) {
		return nil, errors.New("corgi/admin: invalid subproject transfer decision")
	}
	return workspaceCall[SubprojectTransfer](ctx, c, "POST", req, nil, workspace, "transfers", id, action)
}
