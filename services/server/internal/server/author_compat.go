package server

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type AuthorService = author.Service[Run]

type (
	AuthorInput                = author.AuthorInput
	AuthorBatch                = author.AuthorBatch
	AuthorBudget               = author.AuthorBudget
	AuthorCheckpoint           = author.AuthorCheckpoint
	AuthorHistory              = author.AuthorHistory
	AuthorModel                = author.AuthorModel
	AuthorPartial              = author.AuthorPartial
	AuthorPartialOutput        = author.AuthorPartialOutput
	AuthorPlatform             = author.AuthorPlatform
	AuthorRuntime              = author.AuthorRuntime
	AuthorRuntimeData          = author.AuthorRuntimeData
	AuthorUsage                = author.AuthorUsage
	AuthorValidation           = author.AuthorValidation
	BatchModule                = author.BatchModule
	BatchModuleMetadata        = author.BatchModuleMetadata
	BatchUseCase               = author.BatchUseCase
	Conversation               = author.Conversation
	ConversationPage           = author.ConversationPage
	ConversationPageMessage    = author.ConversationPageMessage
	ConversationScript         = author.ConversationScript
	ExternalTask               = author.ExternalTask
	ExternalTaskBundle         = author.ExternalTaskBundle
	ExternalSkillContent       = author.ExternalSkillContent
	ExternalSubmitResult       = author.ExternalSubmitResult
	HarnessToolRequest         = author.HarnessToolRequest
	HistoryItem                = author.HistoryItem
	HistoryPage                = author.HistoryPage
	ModuleSummarySnapshot      = author.ModuleSummarySnapshot
	RuntimeSelection           = author.RuntimeSelection
	SimilarTestSuggestion      = author.SimilarTestSuggestion
	SkillManifest              = author.SkillManifest
	SkillReference             = author.SkillReference
	SkillSnapshot              = author.SkillSnapshot
	SkillFiles                 = author.SkillFiles
	SkillFileSnapshot          = author.SkillFileSnapshot
	ValidationEvidence         = author.ValidationEvidence
	ValidationStats            = author.ValidationStats
	VersionConversationMessage = author.VersionConversationMessage
	VersionConversationPage    = author.VersionConversationPage
	AuthorIntentGate           = author.AuthorIntentGate
	NewTestReviewGate          = author.NewTestReviewGate
	AuthorSubmission           = author.AuthorSubmission[Run]
	SimilarTestDecision        = author.SimilarTestDecision[Run]
	authorChainBudget          = author.ChainBudget
	similarTestCandidate       = author.SimilarTestCandidate
	customReportSession        = author.CustomReportSession
	customReportSettings       = author.CustomReportSettings
	customReportItem           = author.CustomReportItem
	gatewayAuthorSnapshot      = author.GatewayAuthorSnapshot
	externalClaim              = author.ExternalClaim
	externalToolReceipt        = author.ExternalToolReceipt
	conversationPageQuery      = author.ConversationPageQuery
	ToolRegistry               = toolregistry.ToolRegistry
	ToolDefinition             = toolregistry.ToolDefinition
	ToolLimits                 = toolregistry.ToolLimits
)

var (
	authorSkillRoot                = author.AuthorSkillRoot
	snapshotAuthor                 = author.SnapshotAuthor
	snapshotRuntime                = author.SnapshotRuntime
	validateToolSnapshot           = author.ValidateToolSnapshot
	sha256Hex                      = author.Sha256Hex
	validateUserMessage            = author.ValidateUserMessage
	validSkillFiles                = author.ValidSkillFiles
	validAuthorRuntime             = author.ValidAuthorRuntime
	validPrimaryBudget             = author.ValidPrimaryBudget
	configuredAuthorModel          = author.ConfiguredAuthorModel
	loadSkill                      = author.LoadSkill
	readSkillFile                  = author.ReadSkillFile
	validAuthorUsage               = author.ValidAuthorUsage
	readAuthorChainBudget          = author.ReadAuthorChainBudget
	saveAuthorChainBudget          = author.SaveAuthorChainBudget
	nextAuthorChainBudget          = author.NextAuthorChainBudget
	hasBrowserTools                = author.HasBrowserTools
	platformServerTool             = author.PlatformServerTool
	customReportTool               = author.CustomReportTool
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
	standaloneModule               = author.StandaloneModule
	sameModuleContinuationSnapshot = author.SameModuleContinuationSnapshot
	validateModulePartial          = author.ValidateModulePartial
	validationSnapshot             = author.ValidationSnapshot
	freezeGatewayAuthor            = author.FreezeGatewayAuthor
	decodeGatewayAuthorSnapshot    = author.DecodeGatewayAuthorSnapshot
	applyGatewayAuthorSnapshot     = author.ApplyGatewayAuthorSnapshot
	createEditingConversation      = author.CreateEditingConversation
	externalTools                  = author.ExternalTools
	authorIntentErrorCode          = author.AuthorIntentErrorCode
	scrubExternalContext           = author.ScrubExternalContext
	runtimeDigest                  = author.RuntimeDigest
	runtimeProfiles                = author.RuntimeProfiles
	validRuntimeSelection          = author.ValidRuntimeSelection
	resolveAuthorRuntime           = author.ResolveAuthorRuntime
	validRuntimeData               = author.ValidRuntimeData
	externalTaskDefinitions        = author.ExternalTaskDefinitions
	intentContext                  = author.IntentContext
	ErrContinuationBudget          = author.ErrContinuationBudget
	ErrContinuationUsage           = author.ErrContinuationUsage
	ErrAuthorOffTopic              = author.ErrAuthorOffTopic
	ErrAuthorClarification         = author.ErrAuthorClarification
	ErrAuthorPolicy                = author.ErrAuthorPolicy
	ErrSimilarTestDecision         = author.ErrSimilarTestDecision
	ErrSkillUnavailable            = author.ErrSkillUnavailable
	ErrHistoryUnavailable          = author.ErrHistoryUnavailable
	NewAuthorIntentGates           = author.NewAuthorIntentGates
	loadToolRegistry               = toolregistry.Load
	decodeToolRegistry             = toolregistry.Decode
	repositoryFile                 = toolregistry.RepositoryFile
	validateToolArguments          = toolregistry.ValidateArguments
	requiredJSONFields             = core.RequiredJSONFields
	validOutputText                = core.ValidOutputText
)

const (
	authorTimeoutMS        = author.AuthorTimeoutMS
	authorFailureMessage   = author.AuthorFailureMessage
	maxHarnessFrameBytes   = author.MaxHarnessFrameBytes
	MaxAuthorArtifactBytes = author.MaxAuthorArtifactBytes
)

var browserTools = author.BrowserTools

func (r Run) AuthorRunID() string       { return r.ID }
func (r Run) AuthorDraftRevision() *int { return r.DraftRevision }

func (p *Postgres) WithAuthor() *Postgres {
	p.AuthorService = author.NewService(p.DB, author.Dependencies[Run]{
		Tests: p.TestcaseService, Runs: authorRuns{p}, Workspaces: authorWorkspace{p}, Gateway: p.Corgi, Tokens: p.accessTokens,
		Plans: authorPlans{p}, Reports: authorReports{p}, Browser: externalBrowserSnapshot,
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
