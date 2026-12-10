package customreport

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

type reportPreviewEvidence struct {
	Artifact string `json:"artifact"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
}

type reportPreviewStep struct {
	ID        string `json:"stepId"`
	Status    string `json:"status"`
	Error     string `json:"error"`
	Assertion *struct {
		Expected *string `json:"expected"`
		Actual   *string `json:"actual"`
	} `json:"assertion"`
}

type reportPreviewItem struct {
	run.CustomReportItem
	reportPreviewEvidence
}

var previewPage = template.Must(template.New("custom report preview").Funcs(template.FuncMap{
	"status": func(state string) string {
		if label := map[string]string{
			"succeeded": "通過", "failed": "失敗", "timed_out": "逾時", "cancelled": "取消", "interrupted": "中斷",
			"not_run": "未執行", "running": "進行中", "complete": "已保留", "partial": "部分完成",
			"missing": "缺少證據", "ready": "完整", "pending": "產生中", "unavailable": "無法取得",
		}[state]; label != "" {
			return label
		}
		return state
	},
	"reason": func(reason string) string {
		if label := map[string]string{
			"target_not_found": "找不到截圖目標", "target_ambiguous": "截圖目標符合多個元素",
			"target_not_visible": "截圖目標在畫面中不可見", "target_locator_failed": "無法解析或定位截圖目標",
			"target_moved": "截圖期間的目標位置變動", "highlight_not_found": "找不到框選目標",
			"highlight_ambiguous": "框選目標符合多個元素", "highlight_not_visible": "框選目標在截圖範圍內不可見",
			"highlight_locator_failed": "無法解析或定位框選目標", "highlight_moved": "截圖期間的框選位置變動",
			"screenshot_failed": "截圖處理失敗", "screenshot_too_large": "截圖超過大小上限",
			"screenshot_quota": "超過 Run 的截圖額度", "screenshot_unavailable": "截圖未保存",
			"screenshot_write_failed": "截圖寫入失敗", "step_not_run": "尚未執行到這個步驟",
			"step_failed": "步驟失敗，未到達完成後的取證點", "capture_interrupted": "取證完成前已停止",
		}[reason]; label != "" {
			return label
		}
		return reason
	},
}).Parse(`<!doctype html>
<html lang="zh-Hant-TW"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>客製測試報告預覽</title>
<style>
body { max-width: 62rem; margin: 2rem auto; padding: 0 1rem; font: 1rem/1.6 system-ui, sans-serif; }
dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: .25rem 1rem; }
dd { margin: 0; }
dd, p { overflow-wrap: anywhere; white-space: pre-wrap; }
img { display: block; max-width: 100%; height: auto; margin-block: 1rem; }
</style>
</head><body><main>
<h1>客製測試報告預覽</h1>
<dl>
<dt>Test</dt><dd>{{.TestID}}</dd>
<dt>版本</dt><dd>草稿 revision {{.DraftRevision}}</dd>
<dt>Run</dt><dd>{{.EvidenceRunID}}</dd>
<dt>執行嘗試</dt><dd>{{.AttemptID}}</dd>
<dt>開始時間</dt><dd>{{.StartedAt}}</dd>
{{if .FinishedAt}}<dt>結束時間</dt><dd>{{.FinishedAt}}</dd>{{end}}
<dt>測試結果</dt><dd>{{status .RunStatus}}</dd>
<dt>證據狀態</dt><dd>{{status .Status}}</dd>
</dl>
{{if .Error}}<p>{{.Error}}</p>{{end}}
{{if .Items}}<section><h2>取證項目</h2><ol>
{{range .Items}}<li><h3>{{.Title}}</h3>{{if .Description}}<p>{{.Description}}</p>{{end}}
<dl><dt>步驟</dt><dd>{{.StepID}}</dd><dt>時機</dt><dd>{{if eq .Timing "before"}}動作前{{else}}完成後{{end}}</dd>
<dt>取證狀態</dt><dd>{{status .Status}}</dd></dl>
{{if .Reason}}<p>{{reason .Reason}}</p>{{end}}
{{if .Artifact}}<img src="{{.Artifact}}" alt="{{.Title}}的取證畫面">{{end}}</li>{{end}}
</ol></section>{{else}}<p>本次設定為摘要。</p>{{end}}
{{if .Steps}}<section><h2>步驟結果</h2><ol>
{{range .Steps}}<li><h3>{{.ID}}</h3><p>{{status .Status}}</p>{{if .Error}}<p>{{.Error}}</p>{{end}}
{{with .Assertion}}<dl>{{if .Expected}}<dt>預期值</dt><dd>{{.Expected}}</dd>{{end}}
{{if .Actual}}<dt>實際值</dt><dd>{{.Actual}}</dd>{{end}}</dl>{{end}}</li>{{end}}
</ol></section>{{end}}
</main></body></html>`))

// PreviewPage identifies the preview and saved index checked before an HTTP redirect.
type PreviewPage struct {
	preview Preview
	index   run.Artifact
}

func (s *Service) PreparePreviewPage(ctx context.Context, runID, previewID string) (PreviewPage, error) {
	preview, raw, err := s.store.readPreviewForRun(ctx, runID, previewID)
	if err != nil {
		return PreviewPage{}, err
	}
	preview, err = s.resolvePreview(ctx, s.store.db, nil, preview, raw)
	if err != nil {
		return PreviewPage{}, err
	}
	index, err := s.evidence.Artifact(ctx, runID, run.CustomReportIndex)
	if err != nil {
		return PreviewPage{}, err
	}
	return PreviewPage{preview: preview, index: index}, nil
}

func (s *Service) RenderPreviewPage(ctx context.Context, page PreviewPage, files run.ArtifactStorage) ([]byte, error) {
	preview, index := page.preview, page.index
	runID := preview.EvidenceRunID
	raw, err := s.evidence.ReadPreviewIndex(files, index)
	if err != nil {
		return nil, err
	}

	var evidence struct {
		Items []struct {
			ID string `json:"id"`
			reportPreviewEvidence
		} `json:"items"`
		Steps []reportPreviewStep `json:"steps"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return nil, core.ErrNotFound
	}
	outcome, err := s.evidence.Run(ctx, runID)
	if err != nil {
		return nil, err
	}
	artifacts, err := s.evidence.ListArtifacts(ctx, runID)
	if err != nil {
		return nil, err
	}
	saved := make(map[string]bool, len(artifacts))
	for _, item := range artifacts {
		if run.IsScreenshotArtifact(item.Name) {
			saved[item.Name] = true
		}
	}
	byID := make(map[string]reportPreviewEvidence, len(evidence.Items))
	for _, item := range evidence.Items {
		byID[item.ID] = item.reportPreviewEvidence
	}
	content := struct {
		Preview
		TestID, AttemptID, StartedAt, FinishedAt, Error string
		Items                                           []reportPreviewItem
		Steps                                           []reportPreviewStep
	}{
		Preview: preview, TestID: core.StringValue(outcome.TestID), AttemptID: index.AttemptID,
		Steps: evidence.Steps, Error: outcome.Error, StartedAt: outcome.CreatedAt.UTC().Format(time.RFC3339),
	}
	if outcome.StartedAt != nil {
		content.StartedAt = outcome.StartedAt.UTC().Format(time.RFC3339)
	}
	if outcome.FinishedAt != nil {
		content.FinishedAt = outcome.FinishedAt.UTC().Format(time.RFC3339)
	}
	for _, item := range preview.Settings.Items {
		record, exists := byID[item.ID]
		if !exists {
			record.Status, record.Reason = "missing", "step_not_run"
		} else if record.Artifact != "" && !saved[record.Artifact] {
			record.Artifact, record.Status, record.Reason = "", "missing", "screenshot_unavailable"
		}
		content.Items = append(content.Items, reportPreviewItem{item, record})
	}
	var body bytes.Buffer
	if err := previewPage.Execute(&body, content); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
