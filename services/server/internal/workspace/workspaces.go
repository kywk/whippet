package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

type WorkspaceSite struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// A bounded, non-secret snapshot, copied into each immutable revision and task.
type WorkspaceSettings struct {
	Revision       int             `json:"revision"`
	Sites          []WorkspaceSite `json:"sites"`
	DefaultTestURL string          `json:"defaultTestUrl"`
	TimeoutMS      int             `json:"timeoutMs"`
}

func ValidWebsiteURL(raw string) bool {
	if !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 2048 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 ||
		strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		return err == nil && n > 0 && n <= 65535
	}
	return !strings.HasSuffix(u.Host, ":")
}

func SameSettings(a, b *WorkspaceSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Revision == b.Revision && a.DefaultTestURL == b.DefaultTestURL && a.TimeoutMS == b.TimeoutMS && slices.Equal(a.Sites, b.Sites)
}

func SettingsJSON(settings *WorkspaceSettings) string {
	// This closed struct contains only JSON primitives; marshaling cannot fail.
	data, _ := json.Marshal(settings)
	return string(data)
}

func DecodeSettings(data []byte) (*WorkspaceSettings, error) {
	var settings WorkspaceSettings
	if err := json.Unmarshal(data, &settings); err != nil || settings.Revision < 1 || settings.TimeoutMS < 1 || settings.Sites == nil {
		return nil, fmt.Errorf("invalid workspace settings snapshot")
	}
	return &settings, nil
}

func (s *Service) Workspace(ctx context.Context, id string) (Workspace, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	w, pid, err := ReadCore(ctx, tx, id, false)
	if err != nil {
		return w, err
	}
	w, err = FillWorkspace(ctx, tx, w, pid, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return w, err
	}
	if err = tx.Commit(); err != nil {
		return w, err
	}
	return w, nil
}
func Present(workspace Workspace, permissions core.WorkspacePermissions) Workspace {
	workspace.Permissions = &permissions
	if !permissions.ManageSettings {
		workspace.ConversationID = ""
		workspace.CurrentProposal = nil
		workspace.ActiveRunID = nil
		workspace.Roles = []RoleRef{}
		workspace.SecretsAvailable = false
	}
	return workspace
}
