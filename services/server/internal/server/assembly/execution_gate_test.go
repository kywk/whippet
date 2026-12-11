package assembly

import (
	"github.com/whippet/whippet/services/server/internal/author"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func offlineAuthorAllowed(a rundomain.Assignment) bool {
	if a.Kind != "author" || a.Author == nil || author.HasBrowserTools(a.Author) {
		return false
	}
	for _, tool := range a.Author.AllowedTools {
		if tool != "read_draft" && tool != "read_author_snapshot" && tool != "read_validation_report" && tool != "update_draft" && tool != "read_conversation_history" && tool != "read_skill_reference" && tool != "record_conversation_memory" && !author.PlatformServerTool(tool) {
			return false
		}
	}
	return true
}
