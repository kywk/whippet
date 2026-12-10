package server

import (
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func TestGatewayResultRequiresSubmittedAgent(t *testing.T) {
	id := "task-fixture"
	dispatch := gatewayDispatch{task: &id, corgiProject: "project", corgiWorkspace: "workspace", workspace: "local", actor: "actor", target: agentgateway.Target{Type: "agent", ID: "author"}}
	task := agentgateway.Task{ID: id, ProjectID: dispatch.corgiProject, WorkspaceID: dispatch.corgiWorkspace, UserID: dispatch.actor, Capability: gatewayAuthorCapability, AgentID: dispatch.target.ID}
	if !dispatch.owns(task) {
		t.Fatal("matching receipt rejected")
	}
	for _, other := range []string{"another-author", ""} {
		task.AgentID = other
		if dispatch.owns(task) {
			t.Fatalf("accepted receipt for Agent %q", other)
		}
	}
	dispatch.target.ID = ""
	if dispatch.owns(task) {
		t.Fatal("accepted receipt without a pinned Agent ID")
	}
}

func TestGatewayCapabilityMismatchRequiresOwnedUnclaimedTask(t *testing.T) {
	id, attempt, node, version := "task-fixture", "attempt-fixture", "node-fixture", int64(2)
	d := gatewayDispatch{task: &id, corgiProject: "project", corgiWorkspace: "workspace", workspace: "local", actor: "actor",
		target: agentgateway.Target{Type: "agent", ID: "browser"}, kind: "validation", attempt: &attempt, node: &node, version: &version}
	task := agentgateway.Task{ID: id, ProjectID: d.corgiProject, WorkspaceID: d.corgiWorkspace, UserID: d.actor,
		AgentID: d.target.ID, Capability: gatewayAuthorCapability, Status: "cancelled",
		Attempt: &agentgateway.Attempt{ID: attempt, NodeID: node, Version: version}}
	if d.owns(task) || !d.matchesCapabilityMismatch(task) {
		t.Fatal("valid mismatch should be eligible only for cleanup")
	}
	for field, change := range map[string]func(*agentgateway.Task){
		"task":       func(t *agentgateway.Task) { t.ID = "another-task" },
		"project":    func(t *agentgateway.Task) { t.ProjectID = "another-project" },
		"workspace":  func(t *agentgateway.Task) { t.WorkspaceID = "another-workspace" },
		"actor":      func(t *agentgateway.Task) { t.UserID = "another-actor" },
		"agent":      func(t *agentgateway.Task) { t.AgentID = "another-agent" },
		"attempt":    func(t *agentgateway.Task) { t.Attempt.ID = "another-attempt" },
		"node":       func(t *agentgateway.Task) { t.Attempt.NodeID = "another-node" },
		"version":    func(t *agentgateway.Task) { t.Attempt.Version-- },
		"unreported": func(t *agentgateway.Task) { t.Attempt = nil },
		"capability": func(t *agentgateway.Task) { t.Capability = "" },
	} {
		view, lease := task, *task.Attempt
		view.Attempt = &lease
		change(&view)
		if d.matchesCapabilityMismatch(view) {
			t.Errorf("accepted mismatch cleanup with wrong %s", field)
		}
	}
	host := "local-attempt"
	d.hostAttempt = &host
	if d.matchesCapabilityMismatch(task) {
		t.Fatal("accepted mismatch cleanup for an admitted local Worker")
	}
	d.hostAttempt = nil
	d.target.ID, task.AgentID = "", ""
	if d.matchesCapabilityMismatch(task) {
		t.Fatal("accepted mismatch cleanup without the submitted Agent identity")
	}
}
