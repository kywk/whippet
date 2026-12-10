package testcase

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

func CleanTestTags(tags []string, limit int) ([]string, error) {
	if len(tags) > limit {
		return nil, fmt.Errorf("%w: at most %d tags", core.ErrInvalid, limit)
	}
	clean := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		if tag == "" || !utf8.ValidString(tag) || utf8.RuneCountInString(tag) > 32 ||
			strings.HasPrefix(tag, "#") || strings.ContainsAny(tag, ",，") || strings.ContainsFunc(tag, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFEFF'
		}) {
			return nil, fmt.Errorf("%w: tags must be 1–32 characters without spaces, commas or a leading #", core.ErrInvalid)
		}
		if !seen[tag] {
			seen[tag] = true
			clean = append(clean, tag)
		}
	}
	return clean, nil
}

func TagArrayJSON(tags []string) string {
	if tags == nil {
		return "[]"
	}
	return core.JSONText(tags)
}

func (s *Service) PatchTestMetadata(ctx context.Context, testID string, patch TestMetadataPatch) (Test, error) {
	if patch.MetadataRevision < 1 || (patch.Description == nil && patch.BackgroundSummary == nil && patch.Tags == nil) {
		return Test{}, core.ErrInvalid
	}
	if patch.Description != nil && !core.ValidMetadataText(*patch.Description, 16384) {
		return Test{}, fmt.Errorf("%w: description exceeds 16384 bytes or contains invalid text", core.ErrInvalid)
	}
	if patch.BackgroundSummary != nil && !core.ValidMetadataText(*patch.BackgroundSummary, 8192) {
		return Test{}, fmt.Errorf("%w: background summary exceeds 8192 bytes or contains invalid text", core.ErrInvalid)
	}
	var tags any
	if patch.Tags != nil {
		clean, err := CleanTestTags(*patch.Tags, 20)
		if err != nil {
			return Test{}, err
		}
		tags = core.JSONText(clean)
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Test{}, err
	}
	defer tx.Rollback()
	if _, err := lockTestWorkspace(ctx, tx, testID); err != nil {
		return Test{}, err
	}
	revision, versionID, err := lockTestMetadata(ctx, tx, testID)
	if err != nil {
		return Test{}, err
	}
	if revision != patch.MetadataRevision {
		return Test{}, fmt.Errorf("%w: test metadata changed", core.ErrConflict)
	}
	if patch.Description != nil || patch.BackgroundSummary != nil {
		if versionID == nil {
			return Test{}, fmt.Errorf("%w: script notes require a published version", core.ErrConflict)
		}
		if err := saveVersionNotes(ctx, tx, *versionID, patch); err != nil {
			return Test{}, err
		}
	}
	test, err := updateTestTags(ctx, tx, testID, tags)
	if err != nil {
		return Test{}, err
	}
	return test, tx.Commit()
}
