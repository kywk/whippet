package author

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const InitialTestRequests = 3
const similarTestLimit = 6

var ErrSimilarTestDecision = errors.New("similar_test_decision_required")

type SimilarTestSuggestion struct {
	ID        string    `json:"id"`
	TestID    string    `json:"testId"`
	Name      string    `json:"name"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

type SimilarTestDecision[R RunReference] struct {
	Run  *R             `json:"run,omitempty"`
	Test *testcase.Test `json:"test,omitempty"`
}

type newTestReview struct {
	SimilarTestSuggestion
	RunID *string
}

func readNewTestReview(ctx context.Context, q core.QueryDB, s testcase.EditingSession) (*newTestReview, error) {
	var review newTestReview
	err := readReview(ctx, q, s.ID, s.WorkspaceID).
		Scan(&review.ID, &review.TestID, &review.Name, &review.Content, &review.CreatedAt, &review.RunID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	review.CreatedAt = review.CreatedAt.UTC()
	return &review, err
}

type SimilarTestCandidate struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

func purposeTerms(text string) map[string]struct{} {
	terms := map[string]struct{}{}
	var word []rune
	var previousHan rune
	flush := func() {
		if len(word) > 1 {
			terms[string(word)] = struct{}{}
		}
		word = word[:0]
	}
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.Is(unicode.Han, r):
			flush()
			if previousHan != 0 {
				terms[string([]rune{previousHan, r})] = struct{}{}
			}
			previousHan = r
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			word = append(word, r)
			previousHan = 0
		default:
			flush()
			previousHan = 0
		}
	}
	flush()
	return terms
}

func purposeOverlap(request map[string]struct{}, text string) int {
	score := 0
	for term := range purposeTerms(text) {
		if _, ok := request[term]; ok {
			score++
		}
	}
	return score
}

func shortlistSimilarTests(ctx context.Context, tx *sql.Tx, s testcase.EditingSession, messages []core.ChatMessage) ([]SimilarTestCandidate, error) {
	goals := []string{}
	for _, message := range messages {
		if message.Role == "user" {
			goals = append(goals, message.Content)
		}
	}
	terms := purposeTerms(strings.Join(goals, "\n"))
	if len(terms) == 0 {
		return nil, nil
	}
	rows, err := querySimilarTestCandidates(ctx, tx, s.WorkspaceID, s.TestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type ranked struct {
		candidate SimilarTestCandidate
		score     int
	}
	best := make([]ranked, 0, similarTestLimit+1)
	for rows.Next() {
		var item SimilarTestCandidate
		var tags []byte
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &tags); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(tags, &item.Tags); err != nil {
			return nil, err
		}
		score := 4*purposeOverlap(terms, item.Name) + 4*purposeOverlap(terms, strings.Join(item.Tags, " ")) + purposeOverlap(terms, item.Description)
		// Recency breaks ties and gives paraphrases with zero exact overlap a chance.
		best = append(best, ranked{item, score})
		sort.SliceStable(best, func(i, j int) bool { return best[i].score > best[j].score })
		best = best[:min(len(best), similarTestLimit)]
	}
	candidates := make([]SimilarTestCandidate, 0, len(best))
	for _, entry := range best {
		candidates = append(candidates, entry.candidate)
	}
	return candidates, rows.Err()
}

func (p *Service[R]) checkNewTestRequest(ctx context.Context, tx *sql.Tx, s testcase.EditingSession, skill string, messages []core.ChatMessage, continuation bool, decision *intentDecisionInput) (*SimilarTestSuggestion, error) {
	review, err := readNewTestReview(ctx, tx, s)
	if err != nil {
		return nil, err
	}
	latest := messages[len(messages)-1].Content
	if review != nil && review.TestID != "" {
		if !continuation && review.Content == latest {
			return &review.SimilarTestSuggestion, nil
		}
		return nil, ErrSimilarTestDecision
	}
	if continuation {
		return nil, nil
	}
	if gate := p.newTestReview(); review == nil && gate != nil {
		var priorTurns int
		err = countInitialUserTurns(ctx, tx, s.ConversationID, InitialTestRequests).Scan(&priorTurns)
		if err != nil {
			return nil, err
		}
		if priorTurns < InitialTestRequests {
			candidates, err := shortlistSimilarTests(ctx, tx, s, messages)
			if err != nil {
				return nil, err
			}
			if len(candidates) > 0 {
				var match string
				if decision != nil {
					match, err = decision.resolve(skill, messages, candidates)
				} else {
					match, err = gate(IntentContext(ctx, tx, s.WorkspaceID), messages, candidates)
				}
				if err != nil || match == "" {
					return nil, err
				}
				for _, candidate := range candidates {
					if candidate.ID != match {
						continue
					}
					suggestion := &SimilarTestSuggestion{ID: core.NewID(), TestID: match, Name: candidate.Name, Content: latest}
					err = insertReview(ctx, tx, s.ID, suggestion.ID, match, latest).Scan(&suggestion.CreatedAt)
					suggestion.CreatedAt = suggestion.CreatedAt.UTC()
					return suggestion, err
				}
				return nil, ErrAuthorPolicy
			}
		}
	}
	return nil, p.messageIntent(IntentContext(ctx, tx, s.WorkspaceID), decision, skill, messages)
}

func (p *Service[R]) DecideSimilarTest(ctx context.Context, testID, sessionID, reviewID string, revision int, choice string) (SimilarTestDecision[R], error) {
	result := SimilarTestDecision[R]{}
	if !core.ValidID(reviewID) || revision < 1 || (choice != "continue" && choice != "edit") {
		return result, core.ErrInvalid
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	d, session, err := p.tests.RequireEditingDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return result, err
	}
	review, err := readNewTestReview(ctx, tx, session)
	if err != nil {
		return result, err
	}
	if review == nil || review.ID != reviewID {
		return result, core.ErrConflict
	}
	if review.RunID != nil && choice == "continue" {
		run, err := p.runs.ReadEditingRun(ctx, tx, *review.RunID, session.ID)
		if err != nil {
			return result, err
		}
		if run.AuthorDraftRevision() == nil || *run.AuthorDraftRevision() != revision {
			return result, core.ErrConflict
		}
		return SimilarTestDecision[R]{Run: &run}, tx.Commit()
	}
	if review.TestID == "" {
		return result, core.ErrConflict
	}
	if err := core.CheckRevision(revision, d.Revision); err != nil {
		return result, err
	}
	if choice == "edit" {
		var targetID string
		if err = lockSimilarTest(ctx, tx, review.TestID, session.WorkspaceID).Scan(&targetID); err != nil {
			return result, core.DBError(err)
		}
		if _, _, err = p.tests.StartEditingSessionInTx(ctx, tx, targetID); err != nil {
			return result, err
		}
		target, err := p.tests.ReadTest(ctx, tx, targetID)
		if err != nil {
			return result, err
		}
		return SimilarTestDecision[R]{Test: &target}, tx.Commit()
	}
	if _, err = clearReviewMatch(ctx, tx, session.ID); err != nil {
		return result, err
	}
	submission, err := p.CreateAuthorInTx(ctx, tx, d, session, review.Content)
	if err != nil {
		return result, err
	}
	if _, err = bindReviewRun(ctx, tx, session.ID, submission.Run.AuthorRunID()); err != nil {
		return result, err
	}
	return SimilarTestDecision[R]{Run: &submission.Run}, tx.Commit()
}

// SimilarPublishedTest uses the native purpose vocabulary without model calls.
// A recency-only shortlist entry is insufficient to interrupt draft creation.
func SimilarPublishedTest(ctx context.Context, tx *sql.Tx, workspace, name, description string) (string, error) {
	rows, err := querySimilarTestCandidates(ctx, tx, workspace, "")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	terms := purposeTerms(name + " " + description)
	best, match := 0, ""
	for rows.Next() {
		var id, title, detail string
		var tags []byte
		if err = rows.Scan(&id, &title, &detail, &tags); err != nil {
			return "", err
		}
		if strings.EqualFold(strings.TrimSpace(title), name) {
			return id, nil
		}
		var labels []string
		if err = json.Unmarshal(tags, &labels); err != nil {
			return "", err
		}
		score := purposeOverlap(terms, title+" "+detail+" "+strings.Join(labels, " "))
		if score > best && score*2 >= len(terms) {
			best, match = score, id
		}
	}
	return match, rows.Err()
}
