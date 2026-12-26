package interactive

import (
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (p *pagination) runs(r *request, w workspace, a arguments) (any, []resource, string) {
	search := r.tool == "run_search"
	report := r.tool == "report_get"
	if search {
		var exists bool
		if err := r.tx.QueryRowContext(r.ctx, `SELECT EXISTS(SELECT FROM tests WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL AND published_version_id IS NOT NULL)`, w.ID, a.TestID).Scan(&exists); err != nil {
			return nil, nil, "temporarily_unavailable"
		}
		if !exists {
			return nil, nil, "not_found"
		}
	}
	// Bind both the run and its immutable version to the visible test. Never
	// read attachment contents, execution messages, stage arguments or scripts.
	rows, err := r.tx.QueryContext(r.ctx, `SELECT r.queue_seq::text,r.id,r.test_id,v.id,v.version,r.status,r.created_at,r.started_at,r.finished_at,
 EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html'),
 CASE WHEN $5 THEN (SELECT jsonb_agg(jsonb_build_object('id',s->>'id','title',s->>'title') ORDER BY n)
 FROM jsonb_array_elements(v.stages) WITH ORDINALITY x(s,n) WHERE n<=16) END,
 CASE WHEN $5 AND r.status='failed' THEN CASE
 WHEN r.error ~* 'assert|expect[(]' THEN 'assertion'
 WHEN r.error ~* 'time.?out|timed out' THEN 'timeout'
 ELSE 'execution' END END
 FROM runs r JOIN tests t ON t.id=r.test_id AND t.workspace_id=r.workspace_id
 JOIN test_versions v ON v.id=r.version_id AND v.test_id=t.id
 WHERE r.workspace_id=$1 AND r.kind='run' AND t.deleted_at IS NULL AND t.published_version_id IS NOT NULL
 AND ($2='' OR r.test_id=NULLIF($2,'')::uuid) AND ($3='' OR r.id=NULLIF($3,'')::uuid)
 AND ($4='' OR r.queue_seq<NULLIF($4,'')::bigint)
 ORDER BY r.queue_seq DESC LIMIT $6`, w.ID, a.TestID, a.RunID, p.after, report, a.Limit+1)
	if err != nil {
		return nil, nil, "temporarily_unavailable"
	}
	defer rows.Close()
	for rows.Next() {
		var seq, id, testID, versionID, status string
		var version int
		var created time.Time
		var started, finished *time.Time
		var available bool
		var raw []byte
		var category *string
		if rows.Scan(&seq, &id, &testID, &versionID, &version, &status, &created, &started, &finished, &available, &raw, &category) != nil {
			return nil, nil, "temporarily_unavailable"
		}
		data := fields{"runId": id, "testId": testID, "versionId": versionID, "version": version, "status": status, "createdAt": created, "startedAt": started, "finishedAt": finished, "reportAvailable": available}
		if report {
			if !core.Terminal(status) {
				return nil, nil, "not_found"
			}
			data["result"] = status
			if category != nil {
				data["errorCategory"] = *category
			} else if status == "timed_out" {
				data["errorCategory"] = "timeout"
			} else if status != "succeeded" {
				data["errorCategory"] = status
			}
			if available {
				data["reportUrl"] = "/api/runs/" + id + "/artifacts/report.html"
			}
			stages := []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			}{}
			if len(raw) > 0 && json.Unmarshal(raw, &stages) != nil {
				return nil, nil, "temporarily_unavailable"
			}
			for i := range stages {
				stages[i].ID = safeName(stages[i].ID)
				stages[i].Title = safeName(stages[i].Title)
			}
			data["stages"] = stages
		}
		ref := w.resource
		ref.ObjectID, ref.VersionID = id, versionID
		if !search {
			return w.project(data), []resource{ref}, ""
		}
		if !p.add(seq, w.project(data), ref) {
			break
		}
	}
	return p.finish(rows.Err(), search)
}
