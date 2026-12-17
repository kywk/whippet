package admin

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type TaskBudgetQuery struct {
	Scope, SubjectID, Period, Currency string
	At                                 *time.Time
}

type PutTaskBudgetRequest struct {
	Scope           string `json:"scope"`
	SubjectID       string `json:"subject_id"`
	Period          string `json:"period"`
	Currency        string `json:"currency"`
	Mode            string `json:"mode"`
	LimitMinor      string `json:"limit_minor"`
	ExpectedVersion int64  `json:"expected_version"`
	Reason          string `json:"reason"`
}

type TaskBudget struct {
	Scope         string    `json:"scope"`
	SubjectID     string    `json:"subject_id"`
	Period        string    `json:"period"`
	Currency      string    `json:"currency"`
	From          time.Time `json:"from"`
	Before        time.Time `json:"before"`
	Mode          string    `json:"mode"`
	LimitMinor    string    `json:"limit_minor"`
	Version       int64     `json:"version"`
	SettledMinor  string    `json:"settled_minor"`
	ReservedMinor string    `json:"reserved_minor"`
	State         string    `json:"state"`
}

var budgetSubject = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var budgetCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
var budgetAmount = regexp.MustCompile(`^[0-9]+$`)

func validBudget(scope, subject, period, currency string) bool {
	return (scope == "workspace" || scope == "key" || scope == "parent" || scope == "child") &&
		budgetSubject.MatchString(subject) && (period == "day" || period == "month") && budgetCurrency.MatchString(currency)
}

func (c *Client) GetTaskBudget(ctx context.Context, workspace string, q TaskBudgetQuery) (*TaskBudget, error) {
	if !validBudget(q.Scope, q.SubjectID, q.Period, q.Currency) {
		return nil, errors.New("corgi/admin: invalid task budget query")
	}
	params := url.Values{"scope": {q.Scope}, "subject_id": {q.SubjectID}, "period": {q.Period}, "currency": {q.Currency}}
	if q.At != nil {
		params.Set("at", q.At.Format(time.RFC3339Nano))
	}
	return workspaceCall[TaskBudget](ctx, c, "GET", nil, params, workspace, "task-budgets")
}

func (c *Client) PutTaskBudget(ctx context.Context, workspace string, r PutTaskBudgetRequest) (*TaskBudget, error) {
	_, amountErr := strconv.ParseInt(r.LimitMinor, 10, 64)
	if amountErr != nil || !validBudget(r.Scope, r.SubjectID, r.Period, r.Currency) || (r.Mode != "hard" && r.Mode != "shadow") ||
		r.ExpectedVersion < 0 || !budgetAmount.MatchString(r.LimitMinor) ||
		strings.TrimSpace(r.Reason) == "" || strings.ContainsRune(r.Reason, 0) || !utf8.ValidString(r.Reason) || utf8.RuneCountInString(r.Reason) > 256 {
		return nil, errors.New("corgi/admin: invalid task budget update")
	}
	return workspaceCall[TaskBudget](ctx, c, "PUT", r, nil, workspace, "task-budgets")
}
