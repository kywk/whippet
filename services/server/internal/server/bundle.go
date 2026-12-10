package server

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/run"
)

type RunFile = run.RunFile
type RunBundle = run.RunBundle

func bundleForDraft(ctx context.Context, q queryDB, d draftState) (*RunBundle, error) {
	return run.BuildBundle(ctx, q, d, validateModuleArguments)
}

func decodeRunBundle(files, metadata []byte, hash *string, script, origin string) (*RunBundle, error) {
	return run.DecodeBundle(files, metadata, hash, script, origin, validateModuleArguments)
}
