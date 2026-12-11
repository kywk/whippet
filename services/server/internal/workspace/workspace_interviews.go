package workspace

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s *Service) WorkspaceConversation(ctx context.Context, id string) (WorkspaceConversation, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return WorkspaceConversation{}, err
	}
	defer tx.Rollback()
	c, err := ReadConversation(ctx, tx, id)
	if err != nil {
		return c, err
	}
	if err = tx.Commit(); err != nil {
		return c, err
	}
	return c, nil
}

func BindInterviewProposal(w Workspace, previous *WorkspaceInterviewProposal, snapshot *WorkspaceContext, proposal *WorkspaceConfig) error {
	if snapshot != nil && snapshot.WorkspaceID != w.ID {
		return ConfigError()
	}
	if err := AssignTestAccounts(proposal, previous); err != nil {
		return err
	}
	source := w.Settings
	if previous != nil {
		source = &previous.Content
	}
	proposal.LoginRoles = []WorkspaceRole{}
	if source != nil {
		for _, role := range source.LoginRoles {
			if role.RoleID != nil && loginOriginAllowed(proposal, role.LoginOrigin) {
				proposal.LoginRoles = append(proposal.LoginRoles, role)
			}
		}
	}
	return nil
}

func (s *Service) ActWorkspaceProposal(ctx context.Context, id, proposalID, action string, base int) (Workspace, WorkspaceProposal, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, WorkspaceProposal{}, err
	}
	defer tx.Rollback()
	w, pid, err := s.LockSettings(ctx, tx, id)
	if err != nil {
		return w, WorkspaceProposal{}, err
	}
	if action != "cancel" {
		if err := w.Management.State.WorkError(); err != nil {
			return w, WorkspaceProposal{}, err
		}
	}
	proposal, err := readProposal(ctx, tx, id, proposalID, true)
	if err != nil {
		return w, proposal, err
	}
	if (action == "confirm" && proposal.Status == "applied") || (action == "cancel" && proposal.Status == "cancelled") {
		w, err = FillWorkspace(ctx, tx, w, pid, s.config.Secrets != nil, s.config.CredentialTLS)
		return w, proposal, err
	}
	if proposal.Status != "pending" {
		return w, proposal, core.ErrConflict
	}
	currentContext, err := readInterviewRevision(ctx, tx, id, proposal.ConversationID)
	if err != nil {
		return w, proposal, err
	}
	if base != proposal.BaseRevision || base != w.Revision || currentContext != proposal.ContextRevision || pid == nil || *pid != proposal.ID {
		reason := "context_changed"
		if base != w.Revision || base != proposal.BaseRevision {
			reason = "base_revision_changed"
		}
		if err = markProposalStale(ctx, tx, proposal.ID, reason); err != nil {
			return w, proposal, err
		}
		if err := s.retireProposalLogin(ctx, tx, proposal, workspaceLoginState{}); err != nil {
			return w, proposal, err
		}
		if err = tx.Commit(); err != nil {
			return w, proposal, err
		}
		return w, proposal, core.ErrConflict
	}
	switch action {
	case "confirm-scope":
		if len(proposal.Content.Targets) == 0 {
			return w, proposal, ConfigError()
		}
		if !proposal.ScopeConfirmed {
			if err = confirmProposalScope(ctx, tx, proposal.ID); err != nil {
				return w, proposal, err
			}
			if err = confirmWorkspaceScope(ctx, tx, id); err != nil {
				return w, proposal, err
			}
		}
	case "cancel":
		if err = s.work.CancelScopedRuns(ctx, tx, id, "", &proposal.ID); err != nil {
			return w, proposal, err
		}
		if err := s.retireProposalLogin(ctx, tx, proposal, workspaceLoginState{}); err != nil {
			return w, proposal, err
		}
		if err = cancelWorkspaceProposal(ctx, tx, proposal.ID); err != nil {
			return w, proposal, err
		}
		if err = clearWorkspaceScope(ctx, tx, id); err != nil {
			return w, proposal, err
		}
	case "confirm":
		config, err := NormalizeConfig(proposal.Content, true)
		if err != nil {
			return w, proposal, err
		}
		for accountID, draft := range proposal.loginState.Credentials {
			current, err := accountCredential(ctx, tx, id, accountID)
			if err != nil {
				return w, proposal, err
			}
			if !draft.matchesBase(current) {
				return w, proposal, core.ErrConflict
			}
		}
		for _, site := range proposal.SiteReadiness {
			if !site.Ready {
				return w, proposal, ErrWorkspaceSetupIncomplete
			}
		}
		formal, err := promoteWorkspaceLoginState(ctx, tx, proposal)
		if err != nil {
			return w, proposal, err
		}
		if err := s.retireRemovedAccountAccess(ctx, tx, w, &config, formal); err != nil {
			return w, proposal, err
		}
		if err := s.work.CancelProposalLoginRuns(ctx, tx, id, proposal.ID, ""); err != nil {
			return w, proposal, err
		}
		changed := w.Settings == nil || core.JSONText(w.Settings) != core.JSONText(config) || w.Lifecycle != "active" ||
			core.JSONText(w.loginState) != core.JSONText(formal) || len(proposal.loginState.Credentials) != 0
		if changed {
			if w.Settings != nil && ScopeHash(*w.Settings) != ScopeHash(config) {
				if err = s.work.CancelScopedRuns(ctx, tx, id, "", nil); err != nil {
					return w, proposal, err
				}
			}
			w.Revision++
			projection := WorkspaceSettings{Revision: w.Revision, Sites: []WorkspaceSite{}, DefaultTestURL: config.DefaultTestURL, TimeoutMS: config.TimeoutMS}
			for _, target := range config.Targets {
				projection.Sites = append(projection.Sites, WorkspaceSite{Name: target.Name, URL: target.Origin})
			}
			if err = applyCanonicalConfig(ctx, tx, id, config, projection, formal); err != nil {
				return w, proposal, err
			}
			if err = s.drafts.RefreshWorkspaceDrafts(ctx, tx, id, s.config.Secrets != nil); err != nil {
				return w, proposal, err
			}
		}
		if err = applyProposal(ctx, tx, proposal.ID, w.Revision, formal); err != nil {
			return w, proposal, err
		}
	default:
		return w, proposal, core.ErrInvalid
	}
	w, pid, err = ReadCore(ctx, tx, id, false)
	if err != nil {
		return w, proposal, err
	}
	w, err = FillWorkspace(ctx, tx, w, pid, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return w, proposal, err
	}
	proposal, err = readProposal(ctx, tx, id, proposalID, false)
	if err != nil {
		return w, proposal, err
	}
	if err = tx.Commit(); err != nil {
		return w, proposal, err
	}
	return w, proposal, nil
}

func (s *Service) OpenInterview(ctx context.Context, tx *sql.Tx, id string, revision int, contextRevision int64) (Workspace, WorkspaceConversation, error) {
	var c WorkspaceConversation
	w, pid, err := s.LockSettings(ctx, tx, id)
	if err != nil {
		return w, c, err
	}
	if err := w.Management.State.WorkError(); err != nil {
		return w, c, err
	}
	if err = core.CheckRevision(revision, w.Revision); err != nil {
		return w, c, err
	}
	w, err = FillWorkspace(ctx, tx, w, pid, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return w, c, err
	}
	c, err = ReadConversation(ctx, tx, id)
	if err != nil {
		return w, c, err
	}
	if c.ContextRevision != contextRevision || c.ActiveRunID != nil {
		return w, c, core.ErrConflict
	}
	return w, c, nil
}

func (s *Service) RecordInterviewRequest(ctx context.Context, tx *sql.Tx, w Workspace, c WorkspaceConversation, content, runID string) error {
	if err := appendInterviewRequest(ctx, tx, c.ID, content, runID); err != nil {
		return err
	}
	if err := advanceInterviewContext(ctx, tx, c.ID); err != nil {
		return err
	}
	if err := stalePendingProposals(ctx, tx, w.ID); err != nil {
		return err
	}
	if previous := w.CurrentProposal; previous != nil && previous.Status == "pending" {
		if err := s.work.CancelProposalLoginRuns(ctx, tx, w.ID, previous.ID, ""); err != nil {
			return err
		}
	}
	return nil
}

// InterviewTurn tracks the previous proposal until the result and its proposal
// changes have been recorded in the same transaction.
type InterviewTurn struct {
	prior   *WorkspaceProposal
	carried workspaceLoginState
}

func NewInterviewTurn(w Workspace, base int, revision int64, conversationID string) *InterviewTurn {
	var prior *WorkspaceProposal
	if previous := w.CurrentProposal; previous != nil && previous.Status == "stale" && core.StringValue(previous.InvalidationReason) == "context_changed" &&
		previous.BaseRevision == base && previous.ContextRevision+1 == revision && previous.ConversationID == conversationID {
		prior = previous
	}
	return &InterviewTurn{prior: prior}
}

func (s *Service) RetireInterviewPrior(ctx context.Context, tx *sql.Tx, t *InterviewTurn) error {
	if t.prior == nil {
		return nil
	}
	return s.retireProposalLogin(ctx, tx, *t.prior, t.carried)
}

func (s *Service) RecordInterviewOutput(ctx context.Context, tx *sql.Tx, w Workspace, c WorkspaceConversation, runID string, turn *InterviewTurn, message string, summary *string, proposal *WorkspaceConfig) error {
	nextContext := c.ContextRevision + 1
	if err := appendInterviewReply(ctx, tx, c.ID, message, runID); err != nil {
		return err
	}
	if err := updateInterviewContext(ctx, tx, c.ID, nextContext, summary); err != nil {
		return err
	}
	if proposal != nil {
		proposalID := core.NewID()
		hash := ScopeHash(*proposal)
		confirmed := (w.Settings != nil && ScopeHash(*w.Settings) == hash && w.ScopeStatus == "confirmed") || (w.CurrentProposal != nil && w.CurrentProposal.ScopeConfirmed && w.CurrentProposal.ScopeHash == hash && (w.CurrentProposal.Status == "pending" || w.CurrentProposal.Status == "applied" || (w.CurrentProposal.Status == "stale" && core.StringValue(w.CurrentProposal.InvalidationReason) == "context_changed")))
		if previous := w.CurrentProposal; previous != nil && previous.ScopeConfirmed && previous.ScopeHash != hash {
			if err := s.work.CancelScopedRuns(ctx, tx, w.ID, runID, &previous.ID); err != nil {
				return err
			}
		}
		if err := supersedePendingProposals(ctx, tx, w.ID); err != nil {
			return err
		}
		carried, err := deriveProposalLoginState(ctx, tx, w, proposal, turn.prior)
		if err != nil {
			return err
		}
		turn.carried = carried
		if err := insertInterviewProposal(ctx, tx, WorkspaceProposal{ID: proposalID, WorkspaceID: w.ID, ConversationID: c.ID, SourceRunID: runID, BaseRevision: w.Revision, ContextRevision: nextContext, Content: *proposal, ScopeHash: hash, ScopeConfirmed: confirmed}, carried); err != nil {
			return err
		}
		if err := selectCurrentProposal(ctx, tx, w.ID, proposalID, confirmed); err != nil {
			return err
		}
	}
	return nil
}
