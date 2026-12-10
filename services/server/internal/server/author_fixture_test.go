package server

import (
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type (
	authorOutput          = author.AuthorOutput
	workspaceAuthorOutput = author.WorkspaceAuthorOutput
	runtimeProfile        = author.RuntimeProfile
	authorIntentContext   = author.IntentTranscript
	catalogToolCursor     = author.CatalogToolCursor
)

const (
	intentInstructions          = author.IntentInstructions
	conversationPageSize        = author.ConversationPageSize
	initialTestRequests         = author.InitialTestRequests
	versionConversationPageSize = author.VersionConversationPageSize
)

var (
	decodeAuthorOutput          = author.DecodeAuthorOutput
	decodeWorkspaceAuthorOutput = author.DecodeWorkspaceAuthorOutput
	authorCanUpdateDraft        = author.AuthorCanUpdateDraft
	effectiveOutputTokens       = author.EffectiveOutputTokens
	containsHistoryTool         = author.ContainsHistoryTool
	historyPosition             = author.HistoryPosition
	workspaceAuthorToolsValid   = author.WorkspaceAuthorToolsValid
	matchesToolSchema           = toolregistry.MatchesToolSchema
)
