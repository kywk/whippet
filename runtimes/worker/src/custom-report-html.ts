import { stripVTControlCharacters } from "node:util";
import type { ReportIndex } from "./custom-report.js";

const entities = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" } as const;
function escape(value: string): string {
  return stripVTControlCharacters(value).replace(/[&<>"']/g, (character) => entities[character as keyof typeof entities]);
}

const testStatus = { succeeded: "通過", failed: "失敗", timed_out: "逾時", cancelled: "取消" };
const stepStatus = { not_run: "未執行", running: "進行中", succeeded: "完成", failed: "失敗", interrupted: "中斷" };
const itemStatus = { complete: "已保留", partial: "部分完成", missing: "缺少證據", not_run: "未取證" };
const reasons: Record<NonNullable<ReportIndex["items"][number]["reason"]>, string> = {
  target_not_found: "找不到截圖目標",
  target_ambiguous: "截圖目標符合多個元素",
  target_not_visible: "截圖目標在畫面中不可見",
  target_locator_failed: "無法解析或定位截圖目標",
  target_moved: "截圖期間的目標位置變動",
  highlight_not_found: "找不到框選目標",
  highlight_ambiguous: "框選目標符合多個元素",
  highlight_not_visible: "框選目標在截圖範圍內不可見",
  highlight_locator_failed: "無法解析或定位框選目標",
  highlight_moved: "截圖期間的框選位置變動",
  screenshot_failed: "截圖處理失敗",
  screenshot_too_large: "截圖超過大小上限",
  screenshot_quota: "超過 Run 的截圖額度",
  screenshot_unavailable: "截圖無法保留",
  screenshot_write_failed: "截圖寫入失敗",
  step_not_run: "尚未執行到這個步驟",
  step_failed: "步驟失敗，未到達完成後的取證點",
  capture_interrupted: "取證完成前已停止",
};

export function renderCustomReport(index: ReportIndex, screenshots: ReadonlyMap<string, { width: number; height: number }>): string {
  const field = (label: string, value: string) => `<dt>${label}</dt><dd>${escape(value)}</dd>`;
  const evidence = index.items.map((item) => {
    const dimensions = item.artifact ? screenshots.get(item.artifact) : undefined;
    return `<li>
<h3>${escape(item.title)}</h3>
${item.description ? `<p>${escape(item.description)}</p>` : ""}
<dl>${field("步驟", item.stepId)}${field("時機", item.timing === "before" ? "動作前" : "完成後")}${field("取證狀態", itemStatus[item.status])}</dl>
${item.reason ? `<p>${reasons[item.reason]}</p>` : ""}
${item.artifact && dimensions ? `<img src="${escape(item.artifact)}" alt="${escape(item.title)}的取證畫面" width="${dimensions.width}" height="${dimensions.height}">` : ""}
</li>`;
  }).join("\n");
  const steps = index.steps.map((step) => `<li>
<h3>${escape(step.stepId)}</h3>
<p>${stepStatus[step.status]}</p>
${step.error ? `<p>${escape(step.error)}</p>` : ""}
${step.assertion ? `<dl>${step.assertion.expected === undefined ? "" : field("預期值", step.assertion.expected)}${step.assertion.actual === undefined ? "" : field("實際值", step.assertion.actual)}</dl>` : ""}
</li>`).join("\n");
  return `<!doctype html>
<html lang="zh-Hant-TW">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>客製測試報告</title>
<style>
body { max-width: 62rem; margin: 2rem auto; padding: 0 1rem; font: 1rem/1.6 system-ui, sans-serif; }
dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: .25rem 1rem; }
dd { margin: 0; }
dd, p { overflow-wrap: anywhere; white-space: pre-wrap; }
img { display: block; max-width: 100%; height: auto; margin-block: 1rem; }
</style>
</head>
<body><main>
<h1>客製測試報告</h1>
<dl>
${field("Test", index.testId ?? "未提供")}
${field("版本", index.revision === undefined ? index.versionId ?? "未提供" : `草稿 revision ${index.revision}`)}
${field("Run", index.runId)}${field("執行嘗試", index.attemptId)}
${field("開始時間", index.startedAt)}${index.finishedAt ? field("結束時間", index.finishedAt) : ""}
${field("測試結果", index.testStatus ? testStatus[index.testStatus] : "結束前未保存")}
${field("證據狀態", index.status === "complete" ? "完整" : "部分完成")}
</dl>
${index.testError && !index.steps.some((step) => step.error) ? `<p>${escape(index.testError)}</p>` : ""}
${evidence ? `<section><h2>取證項目</h2><ol>${evidence}</ol></section>` : "<p>本次設定為摘要，無取證項目。</p>"}
${steps ? `<section><h2>步驟結果</h2><ol>${steps}</ol></section>` : ""}
</main></body>
</html>\n`;
}
