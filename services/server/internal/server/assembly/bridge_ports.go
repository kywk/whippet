package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/run"
)

// bridgeTools runs claim-scoped read tools through the same author core MCP
// task_tool_call uses (author.ExternalReadTool). Platform and browser tools
// need the MCP token machinery and are not offered to Bridge leases.
type bridgeTools struct{ authoring **author.Service[run.Run] }

func (b bridgeTools) Execute(ctx context.Context, l bridge.Lease, tool string, args json.RawMessage) (json.RawMessage, error) {
	claim := author.ExternalClaim{RunID: l.RunID, AttemptID: l.AttemptID, LeaseID: l.LeaseID, WorkspaceID: l.WorkspaceID, State: "active",
		ExpiresAt: l.ExpiresAt, DeadlineAt: l.DeadlineAt, AllowedTools: l.AllowedTools}
	receipt, handled := (*b.authoring).ExternalReadTool(ctx, claim, tool, args)
	switch {
	case !handled:
		return nil, errors.New("tool is not served to Bridge leases")
	case receipt.Error == "unknown_result":
		return nil, bridge.ErrUnknownResult
	case receipt.Error != "":
		return nil, errors.New(receipt.Error)
	}
	return receipt.Value, nil
}

// bridgeApplier applies a candidate in the Bridge submit transaction.
type bridgeApplier struct{ authoring **author.Service[run.Run] }

func (b bridgeApplier) Apply(ctx context.Context, tx *sql.Tx, l bridge.Lease, _ string, output json.RawMessage) (json.RawMessage, error) {
	if err := (*b.authoring).ApplyExternalSubmission(ctx, tx, l.WorkspaceID, l.RunID, l.AttemptID, output); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

func bridgeToolNames(tools []string) []string {
	out := []string{}
	for _, t := range tools {
		if slices.Contains(author.ExternalReadTools, t) {
			out = append(out, t)
		}
	}
	return out
}
