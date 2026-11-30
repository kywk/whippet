package server

import (
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func TestGatewayResultRequiresSubmittedAgent(t *testing.T) {
	id := "task-fixture"
	dispatch := gatewayDispatch{task: &id, project: "project", workspace: "workspace", actor: "actor", agentID: "author"}
	task := agentgateway.Task{ID: id, ProjectID: dispatch.project, WorkspaceID: dispatch.workspace, UserID: dispatch.actor, Capability: gatewayAuthorCapability, AgentID: dispatch.agentID}
	if !dispatch.owns(task) {
		t.Fatal("matching receipt rejected")
	}
	for _, other := range []string{"another-author", ""} {
		task.AgentID = other
		if dispatch.owns(task) {
			t.Fatalf("accepted receipt for Agent %q", other)
		}
	}
	dispatch.agentID = ""
	if !dispatch.owns(task) {
		t.Fatal("legacy receipt without Agent ID rejected")
	}
}
