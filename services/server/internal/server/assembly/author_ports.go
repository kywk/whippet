package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type authorTests struct{ *testcase.Service }
type authorGateway struct{ *corgi.Service }

func (authorWorkspace) ReadCore(ctx context.Context, q core.QueryDB, id string, lock bool) (workspacedomain.Workspace, *string, error) {
	return workspacedomain.ReadCore(ctx, q, id, lock)
}

func (authorWorkspace) FillWorkspace(ctx context.Context, q core.QueryDB, w workspacedomain.Workspace, proposal *string, secrets bool, tls ...bool) (workspacedomain.Workspace, error) {
	return workspacedomain.FillWorkspace(ctx, q, w, proposal, secrets, tls...)
}

func (authorWorkspace) ForTest(ctx context.Context, q core.QueryDB, test string) (workspacedomain.Workspace, error) {
	return workspacedomain.ForTest(ctx, q, test)
}

func (authorWorkspace) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspacedomain.ArchiveStatus, error) {
	return workspacedomain.LockWorkStatus(ctx, tx, id)
}

func (authorWorkspace) RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return workspacedomain.RequireActiveWorkspace(ctx, tx, id)
}

func (authorWorkspace) ReadConversation(ctx context.Context, q core.QueryDB, id string) (workspacedomain.WorkspaceConversation, error) {
	return workspacedomain.ReadConversation(ctx, q, id)
}

func (authorWorkspace) RunScopeValid(ctx context.Context, q core.QueryDB, w workspacedomain.Workspace, run string) bool {
	return workspacedomain.RunScopeValid(ctx, q, w, run)
}

func (authorWorkspace) FormalAccountBindingAllowed(ctx context.Context, q core.QueryDB, w workspacedomain.Workspace, binding workspacedomain.LoginBinding) error {
	return workspacedomain.FormalAccountBindingAllowed(ctx, q, w, binding)
}

func (authorTests) LockEditingTest(ctx context.Context, tx *sql.Tx, test string, access ...testcase.WorkspaceEditingAccess) (*workspacedomain.WorkspaceSettings, error) {
	return testcase.LockEditingTest(ctx, tx, test, access...)
}

func (authorTests) ReadEditing(ctx context.Context, q core.QueryDB, test, session string) (testcase.EditingSession, error) {
	return testcase.ReadEditing(ctx, q, test, session)
}

func (authorTests) RequireEditingDraft(ctx context.Context, tx *sql.Tx, test, session string, access ...testcase.WorkspaceEditingAccess) (testcase.DraftState, testcase.EditingSession, error) {
	return testcase.RequireEditingDraft(ctx, tx, test, session, access...)
}

func (authorTests) LockDraftState(ctx context.Context, tx *sql.Tx, test string) (testcase.DraftState, error) {
	return testcase.LockDraftState(ctx, tx, test)
}

func (authorTests) SaveDraftScript(ctx context.Context, tx *sql.Tx, d testcase.DraftState, script, origin string) (testcase.DraftState, error) {
	return testcase.SaveDraftScript(ctx, tx, d, script, origin)
}

func (authorTests) ReadTest(ctx context.Context, q core.QueryDB, test string) (testcase.Test, error) {
	return testcase.ReadTest(ctx, q, test)
}

func (authorTests) SummaryTargetKind(ctx context.Context, q core.QueryDB, test string) (string, error) {
	return testcase.SummaryTargetKind(ctx, q, test)
}

func (authorTests) BindDraftSummary(ctx context.Context, tx *sql.Tx, test, run string) error {
	return testcase.BindDraftSummary(ctx, tx, test, run)
}

func (authorTests) ClearDraftSummary(ctx context.Context, tx *sql.Tx, test string) error {
	return testcase.ClearDraftSummary(ctx, tx, test)
}

func (authorTests) SaveDraftSummary(ctx context.Context, tx *sql.Tx, test, run string, out testcase.PublicationSummary) error {
	return testcase.SaveDraftSummary(ctx, tx, test, run, out)
}

func (authorGateway) RecordExternalClaimReceipt(ctx context.Context, q core.Execer, run, token, request string) error {
	return corgi.RecordExternalClaimReceipt(ctx, q, run, token, request)
}

func (authorGateway) ExternalClaimPending(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	return corgi.ExternalClaimPending(ctx, q, token)
}

func (authorGateway) ReserveExternal(ctx context.Context, q core.Execer, run, token, request string) error {
	return corgi.ReserveExternal(ctx, q, run, token, request)
}

func (authorGateway) HasUnreportedExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (bool, error) {
	return corgi.HasUnreportedExternalClaim(ctx, q, run, token)
}

func (authorGateway) FindExternalReservation(ctx context.Context, q core.QueryDB, token, request, workspace string) (string, string, error) {
	return corgi.FindExternalReservation(ctx, q, token, request, workspace)
}

func (authorGateway) LockNextExternalRun(ctx context.Context, q core.QueryDB, workspace, token string) (string, error) {
	return corgi.LockNextExternalRun(ctx, q, workspace, token)
}

func (authorGateway) HasDispatch(ctx context.Context, q core.QueryDB, run, workspace string) (bool, error) {
	return corgi.HasDispatch(ctx, q, run, workspace)
}

func (authorGateway) CheckDispatchActor(ctx context.Context, q core.QueryDB, run string) error {
	return corgi.CheckDispatchActor(ctx, q, run)
}
