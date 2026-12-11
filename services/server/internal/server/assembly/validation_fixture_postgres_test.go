//go:build integration

package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (p *services) enqueueValidationSnapshot(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, bundle *run.RunBundle, source validationSource) (run.Run, error) {
	var input testcase.ValidationBundle
	if bundle != nil {
		input = bundle
	}
	id, err := p.TestcaseService.EnqueueValidationSnapshot(ctx, tx, draft, input, testcaseValidationSource(source))
	if err != nil {
		return run.Run{}, err
	}
	return readRunInTx(ctx, tx, id)
}
