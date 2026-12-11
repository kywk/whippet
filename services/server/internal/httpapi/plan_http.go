package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
)

type planStore interface {
	Plan(context.Context, string, string) (*plandomain.Plan, error)
	SavePlan(context.Context, string, string, int, int, []plandomain.PlanStageInput) (*plandomain.Plan, error)
	ConfirmPlan(context.Context, string, int) (*plandomain.Plan, error)
	CancelPlan(context.Context, string, int) (*plandomain.Plan, error)
}

func (a *API) getPlan(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	session := r.URL.Query().Get("editingSessionId")
	if !core.ValidID(session) {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.Plans
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	plan, err := store.Plan(r.Context(), id, session)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"plan": plan})
}
func (a *API) putPlan(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string                      `json:"editingSessionId"`
		Revision         int                         `json:"revision"`
		PlanRevision     *int                        `json:"planRevision"`
		Stages           []plandomain.PlanStageInput `json:"stages"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !core.ValidID(body.EditingSessionID) || body.Revision < 1 || body.PlanRevision == nil || *body.PlanRevision < 0 {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.Plans
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	plan, err := store.SavePlan(r.Context(), id, body.EditingSessionID, body.Revision, *body.PlanRevision, body.Stages)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"plan": plan})
}
func (a *API) confirmPlan(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		PlanRevision   int             `json:"planRevision"`
		Confirmed      bool            `json:"confirmed"`
		ThroughStageID json.RawMessage `json:"throughStageId"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.PlanRevision < 1 || !body.Confirmed {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.Plans
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var plan *plandomain.Plan
	var err error
	if len(body.ThroughStageID) > 0 {
		var through string
		if json.Unmarshal(body.ThroughStageID, &through) != nil || through == "" {
			a.fail(w, core.ErrInvalid)
			return
		}
		limited := a.services.PlanPartialConfirm
		if limited == nil {
			a.fail(w, core.ErrConflict)
			return
		}
		plan, err = limited.ConfirmPlanThrough(r.Context(), id, body.PlanRevision, through)
	} else {
		plan, err = store.ConfirmPlan(r.Context(), id, body.PlanRevision)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 200, map[string]any{"plan": plan})
}
func (a *API) cancelPlan(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		PlanRevision int `json:"planRevision"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.PlanRevision < 1 {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.Plans
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	plan, err := store.CancelPlan(r.Context(), id, body.PlanRevision)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 200, map[string]any{"plan": plan})
}
func (a *API) publishPlan(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		PlanRevision int    `json:"planRevision"`
		Confirmed    bool   `json:"confirmed"`
		SummaryRunID string `json:"summaryRunId"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.PlanRevision < 1 || !body.Confirmed || !core.ValidID(body.SummaryRunID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.PlanPublish
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	result, err := store.PublishPlan(r.Context(), id, body.PlanRevision, body.SummaryRunID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, result)
}

func (a *API) createPlanSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		PlanRevision    int    `json:"planRevision"`
		ValidationRunID string `json:"validationRunId"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.PlanRevision < 1 || !core.ValidID(body.ValidationRunID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.PlanSummaryCreate
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	run, err := store.CreatePlanSummary(r.Context(), id, body.PlanRevision, body.ValidationRunID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	status := 202
	if run.Status == "succeeded" {
		status = 200
	}
	writeJSON(w, status, map[string]any{"run": run})
}
func (a *API) getPlanSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	store := a.services.PlanSummaryRead
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	summary, err := store.PlanSummary(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"summary": summary})
}
