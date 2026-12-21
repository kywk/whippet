//go:build integration

package assembly

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/plan"
)

func TestP05Progress(t *testing.T) {
	f := newMessages(t, false)
	path := "/api/tests/" + f.owner.TestID + "/editing-sessions/" + f.owner.ID
	read := func() plan.Workflow {
		out := f.call("GET", path, "", "")
		f.check(out, 200, "")
		var body struct{ Workflow plan.Workflow }
		cr2Must(t, json.Unmarshal(out.Body.Bytes(), &body))
		return body.Workflow
	}
	before := read()
	if before.Sequence < 1 || before.Sequence != read().Sequence {
		t.Fatal("unstable snapshot")
	}
	api := newFixtureAPI(f.store, f.store.Artifacts, f.engine, cr2ManagerToken, slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin)
	f.handler = api.Handler(nil)
	ready := make(chan struct{}, 1)
	changed := make(chan struct{}, 1)
	stop := listenProgress(f.ctx, fixtureDatabaseURL(t, f.ctx, f.store), slog.Default(), func(topic string) {
		api.NotifyProgress(topic)
		switch topic {
		case "":
			select {
			case ready <- struct{}{}:
			default:
			}
		case "workflow/" + f.owner.ID:
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	})
	defer stop()
	wait := func(ch chan struct{}) {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("listener timeout")
		}
	}
	wait(ready)
	tx, err := f.store.DB.BeginTx(f.ctx, nil)
	cr2Must(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1", f.owner.ID)
	cr2Must(t, err)
	cr2Must(t, tx.Rollback())
	if read().Sequence != before.Sequence {
		t.Fatal("rollback advanced version")
	}
	event := make(chan *httptest.ResponseRecorder, 1)
	go func() { event <- f.call("GET", path+"/events?after="+strconv.FormatInt(before.Sequence, 10), "", "") }()
	f.submit()
	wait(changed)
	select {
	case out := <-event:
		f.check(out, 200, "")
	case <-time.After(3 * time.Second):
		t.Fatal("event request did not wake")
	}
	accepted := read()
	if accepted.Sequence <= before.Sequence || accepted.RequestID != f.key || accepted.Phase != "preparing" {
		t.Fatal(accepted)
	}
	f.store.WithAuthor().WithPlan()
	f.process()
	current := read()
	if current.Sequence <= accepted.Sequence || current.Run == "" {
		t.Fatal(current)
	}
	for _, tc := range []struct {
		path, kind, id string
		after, want    int64
	}{
		{path, "workflow", f.owner.ID, accepted.Sequence, current.Sequence},
		{f.location, "receipt", f.key, 1, 3},
	} {
		out := f.call("GET", tc.path+"/events?after="+strconv.FormatInt(tc.after, 10), "", "")
		f.check(out, 200, "")
		var ev struct {
			Type, ID string
			Sequence int64
		}
		cr2Must(t, json.Unmarshal(out.Body.Bytes(), &ev))
		if ev.Type != tc.kind || ev.ID != tc.id || ev.Sequence != tc.want {
			t.Fatal(ev)
		}
	}
	f.check(f.call("GET", path+"/events?after=-1", "", ""), 400, "")
	f.check(f.call("GET", f.workspace+"/message-requests/"+core.NewID()+"/events?after=0", "", ""), 404, "")
	f.count(1)
}
