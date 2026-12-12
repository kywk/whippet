import { useState, type ReactNode } from 'react';
import { STATUS_LABELS, type Plan, type Run } from './types';

// Avoid repeating credentials, request dumps or links embedded in free-form errors.
export function diagnostic(text?: string) {
  if (!text) return;
  if (/cookie|authorization|bearer|token|password|passwd|secret|credential|key\b|密碼|金鑰|憑證|https?:\/\/|[\r\n]|[A-Za-z0-9_-]{32}/i.test(text)) {
    return '診斷內容已遮蔽，請核對原始報告或聯絡工作區管理員。';
  }
  return text;
}

// Only local labels and counts may leave the page. Even error text and URLs can identify a site.
export function AdvancedInfo({ plan, run, children }: { plan?: Plan; run?: Run; children?: ReactNode }) {
  const [feedback, setFeedback] = useState('');
  const workflow = plan?.workflow;
  const summary = [
    'Whippet',
    plan && `測試步驟完成 ${plan.stages.filter(stage => stage.status === 'ready').length}/${plan.stages.length}`,
    run && `${run.kind === 'validation' ? '驗證' : run.kind === 'author' ? '製作' : '執行'}結果：${STATUS_LABELS[run.status]}`,
    run && (run.reportUrl ? '有報告' : '未取得報告'),
  ].filter(Boolean).join(' · ');

  async function copy() {
    try {
      await navigator.clipboard.writeText(summary);
      setFeedback('已複製去識別摘要');
    } catch {
      setFeedback('無法存取剪貼簿，請選取上方摘要手動複製。');
    }
  }

  return <details className="advanced-info" onToggle={() => setFeedback('')}>
    <summary>進階資訊</summary>
    <p>{summary}</p>
    <button type="button" className="button secondary compact" onClick={copy}>複製問題摘要</button>
    <span role="status">{feedback}</span>
    {plan && <>
      {plan.error && <p>{diagnostic(plan.error)}</p>}
      <p>Plan {plan.id} · revision {plan.revision}</p>
      {workflow?.taskId && <p>任務編號 {workflow.taskId}</p>}
      {workflow?.attemptId && <p>執行識別 {workflow.attemptId}</p>}
      {workflow?.runId && workflow.runId !== run?.id && <p>原任務 {workflow.runId}</p>}
      {plan.stages.map(stage => {
        const budget = stage.decomposition?.budget;
        return <div key={stage.id}>
          <p>Stage {stage.id} · Module {stage.moduleTestId ?? stage.module?.slug ?? '尚未指定'}</p>
          {stage.moduleVersionId && <p>引用版本 {stage.moduleVersionId}</p>}
          {stage.authorRunId && <p>製作任務 {stage.authorRunId}</p>}
          {stage.validationRunId && <p>驗證任務 {stage.validationRunId}</p>}
          {budget && <p>預算上限 · 模型 {budget.maxModelRequests} 次、工具 {budget.maxToolCalls} 次、{budget.maxDurationMs / 1000} 秒
            {budget.maxOutputTokens != null && `、輸出 ${budget.maxOutputTokens} tokens`}</p>}
        </div>;
      })}
    </>}
    {run?.error && <p>{diagnostic(run.error)}</p>}
    {run && <p>任務編號 {run.id}{run.versionId && ` · 版本 ${run.versionId}`}</p>}
    {children}
  </details>;
}
