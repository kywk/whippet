package assembly

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/run"
)

// bridgeTools serves the same claim-scoped tools MCP task_tool_call does.
// Read tools use the shared author core directly. Platform and browser tools
// run through the MCP claim path via a hidden seat claim (author.BridgeSeat), so
// browser seats are leased from a Manager like any external author, and are not
// tied to the number of Bridge connections.
type bridgeTools struct{ s *services }

func (b bridgeTools) Execute(ctx context.Context, l bridge.Lease, callID, tool string, args json.RawMessage) (json.RawMessage, error) {
	authoring := b.s.AuthorService
	if slices.Contains(author.ExternalReadTools, tool) {
		claim := author.ExternalClaim{RunID: l.RunID, AttemptID: l.AttemptID, LeaseID: l.LeaseID, WorkspaceID: l.WorkspaceID, State: "active",
			ExpiresAt: l.ExpiresAt, DeadlineAt: l.DeadlineAt, AllowedTools: l.AllowedTools}
		return receiptValue(authoring.ExternalReadTool(ctx, claim, tool, args))
	}
	if b.s.externalTools == nil {
		return nil, errors.New("tool is not served to Bridge leases")
	}
	token, err := authoring.BridgeSeat(ctx, l.WorkspaceID, l.RunID, l.AttemptID, l.LeaseID, l.DeadlineAt, l.AllowedTools)
	if err != nil {
		return nil, &bridge.ToolError{Code: "tool_unavailable"}
	}
	return receiptValue(b.s.externalTools.ExecuteExternalTool(ctx, token, l.RunID, l.AttemptID, l.LeaseID, bridgeCallID(l.AttemptID, callID), tool, args), true)
}

func receiptValue(receipt author.ExternalToolReceipt, handled bool) (json.RawMessage, error) {
	switch {
	case !handled:
		return nil, errors.New("tool is not served to Bridge leases")
	case receipt.Error == "unknown_result":
		return nil, bridge.ErrUnknownResult
	case receipt.Error != "":
		code := receipt.Error
		if receipt.Reason != "" {
			code = receipt.Reason
		}
		return nil, &bridge.ToolError{Code: code}
	}
	return receipt.Value, nil
}

// bridgeCallID maps a Bridge callId (any string unique in the attempt) to the
// UUID the MCP receipt tables key on; the mapping is stable so resends dedupe.
func bridgeCallID(attemptID, callID string) string {
	sum := sha256.Sum256([]byte("bridge-call|" + attemptID + "|" + callID))
	sum[6] = sum[6]&0x0f | 0x40
	sum[8] = sum[8]&0x3f | 0x80
	h := hex.EncodeToString(sum[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// bridgeApplier applies a candidate in the Bridge submit transaction.
type bridgeApplier struct{ authoring **author.Service[run.Run] }

func (b bridgeApplier) Apply(ctx context.Context, tx *sql.Tx, l bridge.Lease, _ string, output json.RawMessage) (json.RawMessage, error) {
	if err := (*b.authoring).ApplyExternalSubmission(ctx, tx, l.WorkspaceID, l.RunID, l.AttemptID, output); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}
