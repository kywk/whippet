import { useEffect, useState } from 'react';
import { ReportLink } from './components';
import { RunArtifacts } from './RunArtifacts';
import { StageRetryForm } from './StageRetryForm';
import type { planControls } from './plan';
import type { Plan, Run, WhippetApi } from './types';

export type Recovery = (signal: AbortSignal) => Promise<string>;

interface Props {
  plan: Plan; controls: ReturnType<typeof planControls>; api: WhippetApi; apiBase: string;
  workspace: string; disabled: boolean; validation?: Run;
  submit: (request: Recovery) => Promise<void>;
}

export function PlanRecovery({ plan, controls, api, apiBase, workspace, disabled, validation, submit }: Props) {
  const { stage, message, resume, retry, revalidate, difference } = controls;
  const w = plan.workflow;
  const [source, setSource] = useState<Run>();
  const sourceId = resume ? stage?.authorRunId : stage?.status === 'failed' ? stage.validationRunId : undefined;
  const [unavailable, setUnavailable] = useState(false);
  useEffect(() => {
    setSource(undefined);
    setUnavailable(false);
    if (!sourceId) return;
    const controller = new AbortController();
    api.getRun(sourceId, controller.signal).then(run => {
      if (controller.signal.aborted) return;
      if (run.id === sourceId && run.workspaceId === workspace && run.testId === stage?.moduleTestId &&
          run.kind === (resume ? 'author' : 'validation')) setSource(run);
      else setUnavailable(true);
    }, () => { if (!controller.signal.aborted) setUnavailable(true); });
    return () => controller.abort();
  }, [api, sourceId, workspace, stage?.moduleTestId, resume, w?.sequence]);

  const run = source?.id === sourceId ? source : undefined;
  const evidence = stage ? run : validation;
  const partial = run?.authorPartial;
  const canRevalidate = revalidate && evidence?.id === w?.runId && evidence?.status === 'cancelled';
  function checkReceipt(next: Plan) {
    if (next.testId !== plan.testId || next.editingSessionId !== plan.editingSessionId || next.id !== plan.id)
      throw new Error('回應與目前計畫不符。');
  }
  return <>
    {w && controls.known && <p className="inline-hint">
      {stage && <>目前步驟「{stage.title}」 · </>}上次更新時間 <time dateTime={w.lastProgressAt}>{new Date(w.lastProgressAt).toLocaleString('zh-TW')}</time>
    </p>}
    {message && <p className="blocked-hint">{message}</p>}
    {w && (w.phase === 'blocked' || w.phase === 'reconciling') && <p className="identifier">
      {w.runId && <>原任務 {w.runId} </>}{w.taskId && <>追蹤 ID {w.taskId} </>}{w.attemptId && <>執行識別 {w.attemptId}</>}
    </p>}
    {unavailable && <p>無法核對原步驟紀錄，請重新查詢或聯絡工作區管理員。</p>}
    {difference && <details>
      <summary>查看差異</summary>
      <p>{evidence?.error || stage?.error || '未提供逐項結果'}</p>
      <p>已保留原始紀錄，不會修改預期或自動重跑。</p>
      {evidence?.reportUrl && <ReportLink apiBase={apiBase} reportUrl={evidence.reportUrl} label="查看原始報告" />}
    </details>}
    {run?.kind === 'validation' && <>
      {!difference && <><p>{run.error}</p><ReportLink apiBase={apiBase} reportUrl={run.reportUrl} /></>}
      <RunArtifacts api={api} apiBase={apiBase} run={run} />
    </>}
    {canRevalidate && api.revalidatePlan && <button className="button primary" disabled={disabled} onClick={() => {
      if (disabled || !window.confirm('原驗證可能已送出訂單或變更資料。請先核對網站，確認不會重複寫入。確定以相同內容建立新驗證紀錄？')) return;
      void submit(async signal => {
        const next = await api.revalidatePlan!(plan, crypto.randomUUID(), signal);
        if (next.kind !== 'validation' || next.workspaceId !== workspace || next.testId !== (stage ? stage.moduleTestId : plan.testId) ||
            next.editingSessionId !== evidence.editingSessionId || next.id === w?.runId) throw new Error('新驗證來源不符。');
        return '原紀錄保留，已受理重新驗證。新任務 ' + next.id;
      });
    }}>重新驗證</button>}
    {resume && stage && run?.status === 'succeeded' && partial?.reason === 'checkpoint_saved' &&
      partial.appliedRevision && partial.appliedRevision === stage.draftRevision ? <section>
      <p>已保存候選，僅使用剩餘額度，不重跑前段。{partial.nextStep}</p>
      <button className="button primary" disabled={disabled} onClick={() => void submit(async signal => {
        checkReceipt(await api.continuePlanStage(plan.id, stage.id, { planRevision: plan.revision, sourceRunId: run.id,
          moduleRevision: stage.draftRevision!, confirmed: true }, signal));
        return '已受理續接，正在查詢進度。';
      })}>繼續未完成工作</button>
    </section> : null}
    {retry && stage && <StageRetryForm key={JSON.stringify([plan.id, plan.revision, stage.id, w?.runId])}
      api={api} planId={plan.id} stage={stage} planRevision={plan.revision}
      blocked={disabled || (!!stage.validationRunId && run?.status !== 'failed' && run?.status !== 'timed_out')}
      onSubmit={(id, input) => submit(async signal => {
        checkReceipt(await api.retryStage(plan.id, id, input, signal));
        return '已受理修正，正在查詢進度。';
      })} />}
  </>;
}
