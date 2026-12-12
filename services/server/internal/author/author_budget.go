package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/whippet/whippet/services/server/internal/core"
)

var ErrContinuationBudget = errors.New("continuation_budget_exhausted")
var ErrContinuationUsage = errors.New("continuation_usage_unavailable")

// Worker-owned counters, never model-reported tokens or a monetary invoice.
// A missing receipt consumes the entire allocation; it cannot mint new credit.
type AuthorUsage struct {
	ModelRequests int `json:"modelRequests"`
	ToolCalls     int `json:"toolCalls"`
	DurationMS    int `json:"durationMs"`
}

func (u *AuthorUsage) UnmarshalJSON(raw []byte) error {
	if core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, "modelRequests", "toolCalls", "durationMs") {
		return core.ErrInvalid
	}
	type plain AuthorUsage
	var value plain
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&value) != nil || d.Decode(new(any)) != io.EOF || value.ModelRequests < 0 || value.ToolCalls < 0 || value.DurationMS < 0 {
		return core.ErrInvalid
	}
	*u = AuthorUsage(value)
	return nil
}

func ValidAuthorUsage(u *AuthorUsage, budget *AuthorBudget) bool {
	return u != nil && budget != nil && u.ModelRequests >= 0 && u.ModelRequests <= budget.MaxModelRequests &&
		u.ToolCalls >= 0 && u.ToolCalls <= budget.MaxToolCalls && u.DurationMS >= 1 && u.DurationMS <= budget.MaxDurationMS
}

type ChainBudget struct {
	RootRunID string
	Ordinal   int
	MaxRuns   int
	Limit     AuthorBudget
	Spent     AuthorUsage
}

func (c ChainBudget) remaining() (AuthorBudget, error) {
	b := c.Limit
	if !core.ValidID(c.RootRunID) || c.MaxRuns != 3 || c.Ordinal < 1 || c.Ordinal > c.MaxRuns ||
		b.MaxModelRequests < 1 || b.MaxToolCalls < 0 || b.MaxDurationMS < 1 ||
		c.Spent.ModelRequests < 0 || c.Spent.ToolCalls < 0 || c.Spent.DurationMS < 0 ||
		c.Spent.ModelRequests > b.MaxModelRequests || c.Spent.ToolCalls > b.MaxToolCalls || c.Spent.DurationMS > b.MaxDurationMS {
		return AuthorBudget{}, ErrContinuationUsage
	}
	b.MaxModelRequests -= c.Spent.ModelRequests
	b.MaxToolCalls -= c.Spent.ToolCalls
	b.MaxDurationMS -= c.Spent.DurationMS
	return b, nil
}

func NextAuthorChainBudget(c ChainBudget, input AuthorInput, usage *AuthorUsage) (*ChainBudget, error) {
	remaining, err := c.remaining()
	if err != nil || input.Budget == nil {
		return nil, ErrContinuationUsage
	}
	b := input.Budget
	if b.MaxModelRequests > remaining.MaxModelRequests || b.MaxToolCalls > remaining.MaxToolCalls || b.MaxDurationMS > remaining.MaxDurationMS || EffectiveOutputTokens(b) > EffectiveOutputTokens(&c.Limit) {
		return nil, ErrContinuationUsage
	}
	charged := AuthorUsage{ModelRequests: b.MaxModelRequests, ToolCalls: b.MaxToolCalls, DurationMS: b.MaxDurationMS}
	if usage != nil {
		if !ValidAuthorUsage(usage, b) {
			return nil, ErrContinuationUsage
		}
		charged = *usage
	}
	// Bound before adding, so even corrupt stored counters cannot overflow.
	if charged.ModelRequests > remaining.MaxModelRequests || charged.ToolCalls > remaining.MaxToolCalls || charged.DurationMS > remaining.MaxDurationMS {
		return nil, ErrContinuationUsage
	}
	c.Spent.ModelRequests += charged.ModelRequests
	c.Spent.ToolCalls += charged.ToolCalls
	c.Spent.DurationMS += charged.DurationMS
	remaining, err = c.remaining()
	if err != nil {
		return nil, err
	}
	if c.Ordinal >= c.MaxRuns || remaining.MaxModelRequests < 1 || remaining.MaxDurationMS < 1 {
		return nil, ErrContinuationBudget
	}
	c.Ordinal++
	return &c, nil
}

func EffectiveOutputTokens(b *AuthorBudget) int {
	if b.MaxOutputTokens == nil {
		return 8192
	}
	return *b.MaxOutputTokens
}

func (c ChainBudget) Constrain(input *AuthorInput) error {
	remaining, err := c.remaining()
	if err != nil || input.Budget == nil || remaining.MaxModelRequests < 1 || remaining.MaxDurationMS < 1 {
		return ErrContinuationBudget
	}
	b := *input.Budget
	b.MaxModelRequests = min(b.MaxModelRequests, remaining.MaxModelRequests)
	b.MaxToolCalls = min(b.MaxToolCalls, remaining.MaxToolCalls)
	b.MaxDurationMS = min(b.MaxDurationMS, remaining.MaxDurationMS)
	// Staging in parts needs three calls; the pinned local editor can assemble
	// and self-test one complete candidate in one. Never refill either route.
	minimum := 3
	if slices.Contains(input.AllowedTools, "edit_module_candidate") && slices.Contains(input.AllowedTools, "read_module_candidate_part") && slices.Contains(input.AllowedTools, "commit_module_candidate") {
		minimum = 1
	}
	if ModuleCheckpointAuthor(*input) && (b.MaxModelRequests < minimum || b.MaxToolCalls < minimum) {
		return ErrContinuationBudget
	}
	output := min(EffectiveOutputTokens(&b), EffectiveOutputTokens(&c.Limit))
	if output != 8192 || b.MaxOutputTokens != nil || c.Limit.MaxOutputTokens != nil {
		b.MaxOutputTokens = &output
	}
	input.Budget = &b
	return nil
}

func ReadAuthorChainBudget(ctx context.Context, tx *sql.Tx, source string) (ChainBudget, error) {
	var c ChainBudget
	var limit, spent []byte
	err := readChainBudget(ctx, tx, source).
		Scan(&c.RootRunID, &c.Ordinal, &c.MaxRuns, &limit, &spent)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrContinuationUsage
	}
	if err != nil {
		return c, err
	}
	if json.Unmarshal(limit, &c.Limit) != nil || json.Unmarshal(spent, &c.Spent) != nil {
		return c, ErrContinuationUsage
	}
	_, err = c.remaining()
	return c, err
}

func SaveAuthorChainBudget(ctx context.Context, tx *sql.Tx, runID string, input AuthorInput, chain *ChainBudget) error {
	if input.SkillID != "test-author" && !ModuleCheckpointAuthor(input) && input.Batch == nil {
		return nil
	}
	if chain == nil {
		if input.Budget == nil {
			return ErrContinuationUsage
		}
		chain = &ChainBudget{RootRunID: runID, Ordinal: 1, MaxRuns: 3, Limit: *input.Budget}
	}
	if _, err := chain.remaining(); err != nil {
		return err
	}
	_, err := insertChainBudget(ctx, tx, runID, chain.RootRunID, chain.Ordinal, chain.MaxRuns, core.JSONText(chain.Limit), core.JSONText(chain.Spent))
	return err
}
