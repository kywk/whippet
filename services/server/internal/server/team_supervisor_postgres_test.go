//go:build integration

package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestTEAM1SupervisorOnboardingPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	must(p.Migrate(ctx))
	var err error
	p.Secrets, err = NewSecretVault(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	must(err)
	admin := platformActor{user: platformUser{ID: "dev-admin"}}
	siteManager := platformActor{user: platformUser{ID: "dev-site-admin"}}

	create := func(name, source string) (teamSupervisor, teamSupervisorPrincipal, string) {
		t.Helper()
		supervisor, err := p.createTeamSupervisor(ctx, admin, name, source)
		must(err)
		token, err := p.issueTeamSupervisorAccess(ctx, admin, supervisor.ID, admWorkspaceID)
		must(err)
		principal, err := p.authorizeTeamSupervisor(ctx, token)
		must(err)
		if principal.SupervisorID != supervisor.ID || principal.WorkspaceID != admWorkspaceID {
			t.Fatal("credential resolved the wrong identity")
		}
		return supervisor, principal, token
	}
	a, principalA, accessA := create("Supervisor A", siteAIManaged)
	b, principalB, _ := create("Supervisor B", siteAISelfManaged)
	_, err = p.AuthorizeAgentToken(ctx, accessA)
	wantErr(err, ErrNotFound)
	_, oldToken, err := p.CreateAgentToken(ctx, admWorkspaceID, "Legacy Worker")
	must(err)
	_, err = p.authorizeTeamSupervisor(ctx, oldToken)
	wantErr(err, ErrNotFound)
	_, err = p.listTeamSupervisors(ctx, siteManager, admWorkspaceID)
	wantErr(err, errForbidden)
	_, err = p.configureTeamSupervisorModel(ctx, siteManager, a.ID, a.ConfigVersion, "openai-responses", "fixture-model")
	wantErr(err, errForbidden)

	capA := teamSupervisorCapabilities{ProtocolVersion: 1, ModelSource: siteAIManaged,
		TaskTypes: []string{"author"}, Engines: []string{"builtin"}, Operations: []string{"start"},
		MaxManagedWorkers: 2, MaxWorkerStarts: 1, RequiredModelFields: []string{"provider", "model", "apiKey"}}
	capB := teamSupervisorCapabilities{ProtocolVersion: 1, ModelSource: siteAISelfManaged,
		TaskTypes: []string{"author"}, Engines: []string{"codex"}}
	sessionA, err := p.registerTeamSupervisor(ctx, principalA, capA)
	must(err)
	oldB, err := p.registerTeamSupervisor(ctx, principalB, capB)
	must(err)
	sessionB, err := p.registerTeamSupervisor(ctx, principalB, capB)
	must(err)
	_, err = p.heartbeatTeamSupervisor(ctx, oldB, 0, 1)
	wantErr(err, ErrConflict)
	_, err = p.heartbeatTeamSupervisor(ctx, sessionA, 2, 1)
	wantErr(err, ErrInvalid)
	_, err = p.heartbeatTeamSupervisor(ctx, sessionA, 1, 2)
	must(err)
	_, err = p.heartbeatTeamSupervisor(ctx, sessionB, 0, 1)
	must(err)

	list := func() (teamSupervisorState, teamSupervisorState) {
		t.Helper()
		items, err := p.listTeamSupervisors(ctx, admin, admWorkspaceID)
		must(err)
		if len(items) != 2 {
			t.Fatalf("got %d supervisors, want 2", len(items))
		}
		if items[0].ID == a.ID {
			return items[0], items[1]
		}
		return items[1], items[0]
	}
	stateA, stateB := list()
	if stateA.ID == stateB.ID || !stateA.Online || !stateB.Online || stateA.ReadyForAI || stateB.ReadyForAI ||
		!slices.Equal(stateA.Missing, []string{"provider", "model", "apiKey"}) {
		t.Fatal("initial roster did not distinguish connection from model readiness")
	}
	if stateA.FreeStarts == nil || *stateA.FreeStarts != 1 || stateB.FreeStarts == nil || *stateB.FreeStarts != 0 {
		t.Fatal("supervisor heartbeats did not preserve independent capacity")
	}
	a, err = p.configureTeamSupervisorModel(ctx, admin, a.ID, a.ConfigVersion, "openai-responses", "fixture-model")
	must(err)
	stateA, err = p.teamSupervisorSettings(ctx, sessionA)
	must(err)
	if !stateA.Online || !slices.Equal(stateA.Missing, []string{"apiKey"}) {
		t.Fatal("connected supervisor cannot see the outstanding Key requirement")
	}
	_, err = p.beginTeamSupervisorProbe(ctx, sessionA, a.ConfigVersion)
	wantErr(err, errSiteAINotReady)

	probeB, err := p.beginTeamSupervisorProbe(ctx, sessionB, b.ConfigVersion)
	must(err)
	must(p.finishTeamSupervisorProbe(ctx, sessionB, probeB.ID, "passed"))
	keyA := "fixture-team-supervisor-a"
	_, err = p.changeTeamSupervisorKey(ctx, admin, b.ID, b.ConfigVersion, &keyA)
	wantErr(err, errSiteAIAction)
	a, err = p.changeTeamSupervisorKey(ctx, admin, a.ID, a.ConfigVersion, &keyA)
	must(err)
	probeA, err := p.beginTeamSupervisorProbe(ctx, sessionA, a.ConfigVersion)
	must(err)
	wantErr(p.finishTeamSupervisorProbe(ctx, sessionA, probeA.ID, "passed"), ErrConflict)
	_, err = p.resolveManagedTeamSupervisorProbeKey(ctx, sessionB, probeA.ID)
	wantErr(err, ErrCredentialUnavailable)
	resolved, err := p.resolveManagedTeamSupervisorProbeKey(ctx, sessionA, probeA.ID)
	must(err)
	if resolved != keyA {
		t.Fatal("managed probe resolved the wrong Key")
	}
	must(p.finishTeamSupervisorProbe(ctx, sessionA, probeA.ID, "provider_auth_failed"))
	stateA, stateB = list()
	if stateA.ModelStatus != siteAIFailed || stateA.ModelReason != "provider_auth_failed" || !stateB.ReadyForAI {
		t.Fatal("model failure affected the other supervisor or was absent from the roster")
	}
	retryA, err := p.beginTeamSupervisorProbe(ctx, sessionA, a.ConfigVersion)
	must(err)
	if retryA.ID == probeA.ID {
		t.Fatal("probe retry reused a completed challenge")
	}
	_, err = p.resolveManagedTeamSupervisorProbeKey(ctx, sessionA, retryA.ID)
	must(err)
	must(p.finishTeamSupervisorProbe(ctx, sessionA, retryA.ID, "passed"))
	must(p.finishTeamSupervisorProbe(ctx, sessionA, retryA.ID, "passed"))
	stateA, stateB = list()
	if !stateA.ReadyForAI || !stateB.ReadyForAI || strings.Contains(jsonText([]teamSupervisorState{stateA, stateB}), keyA) {
		t.Fatal("roster did not report safe, independent readiness")
	}

	var nonce, sealed []byte
	must(p.DB.QueryRowContext(ctx, `SELECT key_nonce,key_ciphertext FROM team_supervisors WHERE id=$1`, a.ID).Scan(&nonce, &sealed))
	if bytes.Contains(sealed, []byte(keyA)) {
		t.Fatal("managed Key was stored in plaintext")
	}
	_, err = p.Secrets.openModelKey(teamSupervisorKeyAAD(b.ID, a.KeyVersion), nonce, sealed)
	wantErr(err, ErrSecretsUnavailable)
	rotated := "fixture-team-supervisor-a-rotated"
	a, err = p.changeTeamSupervisorKey(ctx, admin, a.ID, a.ConfigVersion, &rotated)
	must(err)
	wantErr(p.finishTeamSupervisorProbe(ctx, sessionA, retryA.ID, "passed"), ErrConflict)
	_, err = p.resolveManagedTeamSupervisorProbeKey(ctx, sessionA, retryA.ID)
	wantErr(err, ErrCredentialUnavailable)
	stateA, stateB = list()
	if stateA.ReadyForAI || !stateB.ReadyForAI {
		t.Fatal("Key rotation did not fence only the affected supervisor")
	}
	a, err = p.changeTeamSupervisorKey(ctx, admin, a.ID, a.ConfigVersion, nil)
	must(err)
	if a.KeyConfigured {
		t.Fatal("revoked Key remained configured")
	}

	other, err := p.CreateWorkspace(ctx, "Other Team Workspace")
	must(err)
	otherAccess, err := p.issueTeamSupervisorAccess(ctx, admin, a.ID, other.ID)
	must(err)
	otherPrincipal, err := p.authorizeTeamSupervisor(ctx, otherAccess)
	must(err)
	if otherPrincipal.WorkspaceID != other.ID || otherPrincipal.SupervisorID != a.ID {
		t.Fatal("second Workspace did not keep the stable supervisor identity")
	}
	wrongWorkspace := principalA
	wrongWorkspace.WorkspaceID = other.ID
	_, err = p.registerTeamSupervisor(ctx, wrongWorkspace, capA)
	wantErr(err, ErrNotFound)
	_, err = p.issueTeamSupervisorAccess(ctx, admin, a.ID, admWorkspaceID)
	must(err)
	_, err = p.authorizeTeamSupervisor(ctx, accessA)
	wantErr(err, ErrNotFound)
	_, err = p.heartbeatTeamSupervisor(ctx, sessionA, 1, 2)
	wantErr(err, ErrNotFound)
	must(p.revokeTeamSupervisorAccess(ctx, admin, a.ID, other.ID))
	_, err = p.authorizeTeamSupervisor(ctx, otherAccess)
	wantErr(err, ErrNotFound)

	_, err = p.DB.ExecContext(ctx, `UPDATE team_supervisor_registrations SET expires_at=now()-interval '1 second' WHERE connection_id=$1`, sessionB.ConnectionID)
	must(err)
	_, stateB = list()
	if stateB.Online || stateB.ReadyForAI || stateB.FreeTasks != nil {
		t.Fatal("expired heartbeat was counted as active capacity")
	}
	_, err = p.heartbeatTeamSupervisor(ctx, sessionB, 0, 1)
	wantErr(err, ErrConflict)
	must(p.revokeTeamSupervisor(ctx, admin, a.ID))
	stateA, _ = list()
	if stateA.ModelReason != "supervisor_revoked" || stateA.Online {
		t.Fatal("revoked supervisor was still active")
	}
}
