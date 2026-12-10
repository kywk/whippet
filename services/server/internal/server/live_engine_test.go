package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

type liveFlowStore struct{ *flowStore }

func (s *liveFlowStore) LiveTarget(ctx context.Context, id string) (LiveTarget, error) {
	run, err := s.Run(ctx, id)
	if err != nil {
		return LiveTarget{}, err
	}
	target := LiveTarget{RunID: id, TestID: stringValue(run.TestID), Status: run.Status}
	if assigned := s.assigned[id]; assigned != nil {
		target.ManagerID, target.AttemptID = assigned.ManagerID, assigned.AttemptID
	}
	return target, nil
}

func TestLiveControlBindingAndEngineTerminalCleanup(t *testing.T) {
	ctx := context.Background()
	store := &liveFlowStore{newFlowStore()}
	run, _ := store.CreateRun(ctx, store.testID)
	engine := NewEngine(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	peer := &recordPeer{}
	manager, err := engine.Attach(ctx, "manager-test", 1, peer)
	if err != nil {
		t.Fatal(err)
	}
	testHeartbeat(t, engine, manager, nil)
	if err := engine.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	commands := make(chan LiveCommand, 2)
	hub := NewLiveHub(store, recordingLiveController{engine, commands}, nil)
	engine.SetLiveHub(hub)
	viewer, err := hub.OpenViewer(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	command := <-commands
	if err := engine.SendLiveCommand(ctx, command); err != nil {
		t.Fatal(err)
	}
	if peer.messages[1].Type != "live.start" || peer.messages[1].AttemptID != store.assigned[run.ID].AttemptID {
		t.Fatal("live start binding incorrect")
	}
	old := command
	old.ManagerEpoch = "previous-epoch"
	if err := engine.SendLiveCommand(ctx, old); err == nil {
		t.Fatal("old Manager epoch received live start")
	}
	if err := engine.Handle(ctx, manager, NewEnvelope("result", "manager-test", run.ID, store.assigned[run.ID].AttemptID, Result{Status: "failed"})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-viewer.Viewer.Done:
	default:
		t.Fatal("result did not close live session")
	}
	stop := <-commands
	if stop.Type != "live.stop" || stop.ViewerID != viewer.ViewerID {
		t.Fatal("terminal cleanup stop mismatch")
	}
	if err := engine.SendLiveCommand(ctx, stop); err != nil {
		t.Fatal("stop must remain valid after terminal", err)
	}
}

type recordingLiveController struct {
	*Engine
	commands chan LiveCommand
}

func (c recordingLiveController) QueueLiveCommand(command LiveCommand) error {
	if err := c.Engine.QueueLiveCommand(command); err != nil {
		return err
	}
	c.commands <- command
	return nil
}
