package manager

import (
	"encoding/json"
	"sync"
	"testing"
)

type liveToolObservation struct {
	mu                       sync.Mutex
	pending                  map[string]toolRequest
	searched, read, proposed bool
	calls, success           int
	candidateRef             string
	feedbackMapped           bool
	expected                 string
}

func (o *liveToolObservation) request(q toolRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.pending[q.RequestID] = q
	o.calls++
}
func (o *liveToolObservation) response(raw []byte) {
	var reply toolReply
	if json.Unmarshal(raw, &reply) != nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	q, ok := o.pending[reply.RequestID]
	if ok && reply.AttemptID == q.AttemptID && q.Name == "catalog_search" && reply.Error == "catalog_search_invalid_request" {
		o.feedbackMapped = true
	}
	if !ok || reply.AttemptID != q.AttemptID || reply.Error != "" {
		return
	}
	delete(o.pending, reply.RequestID)
	var result map[string]json.RawMessage
	if json.Unmarshal(reply.Result, &result) != nil || result["error"] != nil {
		return
	}
	o.success++
	switch q.Name {
	case "catalog_search":
		var items []struct {
			VersionID string `json:"versionId"`
		}
		if json.Unmarshal(result["items"], &items) == nil {
			for _, item := range items {
				if item.VersionID == o.expected {
					o.searched = true
				}
			}
		}
	case "catalog_get":
		var args struct {
			VersionID string `json:"moduleVersionId"`
		}
		var version string
		if json.Unmarshal(q.Arguments, &args) == nil && json.Unmarshal(result["versionId"], &version) == nil && o.searched && args.VersionID == o.expected && version == o.expected {
			o.read = true
		}
	case "propose_plan":
		var candidate bool
		var ref string
		var canonical []struct {
			Action    string `json:"action"`
			VersionID string `json:"moduleVersionId"`
		}
		valid := json.Unmarshal(result["candidate"], &candidate) == nil && candidate && json.Unmarshal(result["candidateRef"], &ref) == nil && uuidPattern.MatchString(ref) && json.Unmarshal(result["stages"], &canonical) == nil && len(canonical) == 1
		var proposed struct {
			Stages []struct {
				Action    string `json:"action"`
				VersionID string `json:"moduleVersionId"`
			} `json:"stages"`
		}
		valid = valid && json.Unmarshal(q.Arguments, &proposed) == nil && len(proposed.Stages) == 1 && proposed.Stages[0].Action == "reuse" && proposed.Stages[0].VersionID == o.expected
		if valid && o.read && canonical[0].Action == "reuse" && canonical[0].VersionID == o.expected {
			o.proposed = true
			o.candidateRef = ref
		} else {
			o.proposed = false
			o.candidateRef = ""
		}
	}
}

func TestM106LiveModelPackagedPlanner(t *testing.T) {
	a := platformAuthorFixture(t, "usecase-planner")
	actualSkillPin(t, a)
	var budget skillBudget
	var model skillModel
	if json.Unmarshal(a.Budget, &budget) != nil || budget.MaxModelRequests != 8 || budget.MaxToolCalls != 12 || budget.MaxDurationMS != 180000 {
		t.Fatal("Server live fixture budget no longer matches packaged planner")
	}
	if json.Unmarshal(a.Model, &model) != nil || model.Provider != "opencode" || model.Model == "" || model.ReasoningEffort == "" {
		t.Fatal("invalid pinned model")
	}
	if _, err := validCapabilitySnapshot(a); err != nil {
		t.Fatal("packaged registry/primary pins invalid")
	}
}
