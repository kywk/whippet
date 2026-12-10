package server

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type AuthorService = author.Service[Run]

type (
	AuthorInput             = author.AuthorInput
	AuthorBatch             = author.AuthorBatch
	AuthorBudget            = author.AuthorBudget
	AuthorCheckpoint        = author.AuthorCheckpoint
	AuthorHistory           = author.AuthorHistory
	AuthorModel             = author.AuthorModel
	AuthorPartial           = author.AuthorPartial
	AuthorPartialOutput     = author.AuthorPartialOutput
	AuthorPlatform          = author.AuthorPlatform
	AuthorRuntime           = author.AuthorRuntime
	AuthorRuntimeData       = author.AuthorRuntimeData
	AuthorUsage             = author.AuthorUsage
	BatchModule             = author.BatchModule
	BatchModuleMetadata     = author.BatchModuleMetadata
	BatchUseCase            = author.BatchUseCase
	Conversation            = author.Conversation
	ConversationPage        = author.ConversationPage
	ConversationScript      = author.ConversationScript
	ExternalTask            = author.ExternalTask
	ExternalSubmitResult    = author.ExternalSubmitResult
	HarnessToolRequest      = author.HarnessToolRequest
	HistoryPage             = author.HistoryPage
	ModuleSummarySnapshot   = author.ModuleSummarySnapshot
	RuntimeSelection        = author.RuntimeSelection
	SkillManifest           = author.SkillManifest
	SkillSnapshot           = author.SkillSnapshot
	SkillFiles              = author.SkillFiles
	SkillFileSnapshot       = author.SkillFileSnapshot
	ValidationEvidence      = author.ValidationEvidence
	ValidationStats         = author.ValidationStats
	VersionConversationPage = author.VersionConversationPage
	AuthorIntentGate        = author.AuthorIntentGate
	NewTestReviewGate       = author.NewTestReviewGate
	AuthorSubmission        = author.AuthorSubmission[Run]
	SimilarTestDecision     = author.SimilarTestDecision[Run]
	authorChainBudget       = author.ChainBudget
	similarTestCandidate    = author.SimilarTestCandidate
	customReportSession     = author.CustomReportSession
	customReportSettings    = author.CustomReportSettings
	customReportItem        = author.CustomReportItem
	externalClaim           = author.ExternalClaim
	externalToolReceipt     = author.ExternalToolReceipt
	conversationPageQuery   = author.ConversationPageQuery
	ToolRegistry            = toolregistry.ToolRegistry
	ToolDefinition          = toolregistry.ToolDefinition
)

var (
	snapshotAuthor                 = author.SnapshotAuthor
	snapshotRuntime                = author.SnapshotRuntime
	validateToolSnapshot           = author.ValidateToolSnapshot
	sha256Hex                      = author.Sha256Hex
	validateUserMessage            = author.ValidateUserMessage
	validSkillFiles                = author.ValidSkillFiles
	validAuthorRuntime             = author.ValidAuthorRuntime
	loadSkill                      = author.LoadSkill
	readSkillFile                  = author.ReadSkillFile
	readAuthorChainBudget          = author.ReadAuthorChainBudget
	nextAuthorChainBudget          = author.NextAuthorChainBudget
	hasBrowserTools                = author.HasBrowserTools
	platformServerTool             = author.PlatformServerTool
	decodeHarnessRequest           = author.DecodeHarnessRequest
	readAuthorSnapshot             = author.ReadAuthorSnapshot
	conversationHistorySnapshot    = author.ConversationHistorySnapshot
	editingAuthorInput             = author.EditingAuthorInput
	decodeSummaryOutput            = author.DecodeSummaryOutput
	decodeExternalSummaryOutput    = author.DecodeExternalSummaryOutput
	validateAuthorPlatform         = author.ValidateAuthorPlatform
	decodeModuleAuthorOutput       = author.DecodeModuleAuthorOutput
	decodePlannerAuthorOutput      = author.DecodePlannerAuthorOutput
	moduleCheckpointAuthor         = author.ModuleCheckpointAuthor
	sameModuleContinuationSnapshot = author.SameModuleContinuationSnapshot
	validationSnapshot             = author.ValidationSnapshot
	freezeGatewayAuthor            = author.FreezeGatewayAuthor
	decodeGatewayAuthorSnapshot    = author.DecodeGatewayAuthorSnapshot
	externalTools                  = author.ExternalTools
	authorIntentErrorCode          = author.AuthorIntentErrorCode
	scrubExternalContext           = author.ScrubExternalContext
	runtimeDigest                  = author.RuntimeDigest
	runtimeProfiles                = author.RuntimeProfiles
	resolveAuthorRuntime           = author.ResolveAuthorRuntime
	intentContext                  = author.IntentContext
	ErrContinuationBudget          = author.ErrContinuationBudget
	ErrContinuationUsage           = author.ErrContinuationUsage
	ErrAuthorOffTopic              = author.ErrAuthorOffTopic
	ErrAuthorClarification         = author.ErrAuthorClarification
	ErrAuthorPolicy                = author.ErrAuthorPolicy
	ErrSimilarTestDecision         = author.ErrSimilarTestDecision
	ErrSkillUnavailable            = author.ErrSkillUnavailable
	ErrHistoryUnavailable          = author.ErrHistoryUnavailable
	loadToolRegistry               = toolregistry.Load
	repositoryFile                 = toolregistry.RepositoryFile
	validateToolArguments          = toolregistry.ValidateArguments
	requiredJSONFields             = core.RequiredJSONFields
	validOutputText                = core.ValidOutputText
)

const (
	authorTimeoutMS        = author.AuthorTimeoutMS
	maxHarnessFrameBytes   = author.MaxHarnessFrameBytes
	MaxAuthorArtifactBytes = author.MaxAuthorArtifactBytes
)

var browserTools = author.BrowserTools

func (r Run) AuthorRunID() string       { return r.ID }
func (r Run) AuthorDraftRevision() *int { return r.DraftRevision }

func (p *Postgres) WithAuthor() *Postgres {
	p.AuthorService = author.NewService(p.DB, author.Dependencies[Run]{
		Tests: authorTests{p.TestcaseService}, Runs: authorRuns{p}, Workspaces: authorWorkspace{p}, Gateway: authorGateway{p.Corgi}, Tokens: p.accessTokens,
		Plans: authorPlans{p}, Reports: authorReports{p}, Browser: authorBrowserLeases{},
		AuthorIntent:  func() AuthorIntentGate { return p.AuthorIntent },
		NewTestReview: func() NewTestReviewGate { return p.NewTestReview },
	})
	return p
}

type authorWorkspace struct{ *Postgres }

func (w authorWorkspace) HasSecretVault() bool { return w.SecretVault() != nil }

func (p *Postgres) completeAuthor(ctx context.Context, test, manager, run, attempt string, incoming Result) error {
	return p.CompleteAuthor(ctx, test, manager, run, attempt, author.CompletionResult{Status: incoming.Status, Error: incoming.Error})
}

func (p *Postgres) completeWorkspaceAuthor(ctx context.Context, workspace, manager, run, attempt string, incoming Result) error {
	return p.CompleteWorkspaceAuthor(ctx, workspace, manager, run, attempt, author.CompletionResult{Status: incoming.Status, Error: incoming.Error})
}

type plannerAuthorOutput = author.PlannerAuthorOutput
type moduleAuthorOutput = author.ModuleAuthorOutput

var (
	historySequence   = author.HistorySequence
	searchToolCatalog = author.SearchToolCatalog
	equalBytes        = author.EqualBytes
	harnessCursor     = author.HarnessCursor
)

type summaryOutput = author.SummaryOutput

type authorBrowserLeases struct{ browser.LifecycleStore }

func (authorBrowserLeases) Snapshot(ctx context.Context, q core.QueryDB, workspace workspacedomain.Workspace, token, run string, session *string) (*workspacedomain.WorkspaceContext, error) {
	return browser.ExternalBrowserSnapshot(ctx, q, workspace, token, run, session)
}
