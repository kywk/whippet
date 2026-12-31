import { t } from './i18n';
import type { Plan, PlanStageInput, PlanSummary } from './types';

export const PLAN_ACTIVE_POLL_MS = 3_000;
export const PLAN_IDLE_POLL_MS = 30_000;

export function editableStage(stage: PlanStageInput): PlanStageInput {
  return { id: stage.id, title: stage.title, action: stage.action,
    ...(stage.action !== 'create' && stage.moduleTestId ? { moduleTestId: stage.moduleTestId } : {}),
    ...(stage.action !== 'create' && stage.moduleVersionId ? { moduleVersionId: stage.moduleVersionId } : {}),
    ...(stage.module ? { module: { slug: stage.module.slug, moduleKind: stage.module.moduleKind, description: stage.module.description } } : {}),
    args: stage.args, ...(stage.bind ? { bind: stage.bind } : {}) };
}

export function parseStageEditor(text: string, priorStageIDs: Iterable<string> = []): PlanStageInput[] {
  const value: unknown = JSON.parse(text);
  if (!Array.isArray(value) || value.length < 1 || value.length > 32) throw new Error(t('plan.aPlanMustContain132'));
  const seen = new Set<string>(priorStageIDs);
  const object = (item: unknown): item is Record<string, unknown> => Boolean(item && typeof item === 'object' && !Array.isArray(item));
  for (const item of value) {
    if (!object(item) || Object.keys(item).some((key) => !['id', 'title', 'action', 'moduleTestId', 'moduleVersionId', 'module', 'args', 'bind'].includes(key))) throw new Error(t('plan.stagesCanOnlyIncludeIdTitle'));
    if (typeof item.id !== 'string' || !item.id.trim() || item.id.length > 64 || seen.has(item.id) || typeof item.title !== 'string' || !item.title.trim()) throw new Error(t('plan.eachStageIdMustBeUnique'));
    if (!['reuse', 'modify', 'create'].includes(String(item.action))) throw new Error(t('plan.stageActionMustBeReuseModify'));
    if (item.action === 'create') {
      const module = item.module;
      if (!object(module) || Object.keys(module).some((key) => !['slug', 'moduleKind', 'description'].includes(key)) || typeof module.slug !== 'string' || !/^[a-z][a-z0-9-]{0,63}$/.test(module.slug) || !['setup', 'step', 'page'].includes(String(module.moduleKind)) || typeof module.description !== 'string' || item.moduleVersionId !== undefined || item.moduleTestId !== undefined) throw new Error(t('plan.aNewStageNeedsAValid'));
    } else if (typeof item.moduleVersionId !== 'string' || !item.moduleVersionId.trim() || item.module !== undefined) throw new Error(t('plan.aReusedOrModifiedStageNeeds'));
    if (item.moduleTestId !== undefined && typeof item.moduleTestId !== 'string') throw new Error(t('plan.moduletestidMustBeAString'));
    if (item.bind !== undefined && typeof item.bind !== 'string') throw new Error(t('plan.bindMustBeAString'));
    if (!object(item.args)) throw new Error(t('plan.argsMustBeAnObjectOf'));
    for (const [key, arg] of Object.entries(item.args)) {
      if (['page', '__proto__', 'prototype', 'constructor'].includes(key) || !object(arg)) throw new Error(t('plan.argumentsCannotOverridePageOrReserved'));
      if (arg.kind === 'binding') {
        if (Object.keys(arg).some((key) => !['kind', 'stageId', 'path'].includes(key)) || typeof arg.stageId !== 'string' || !seen.has(arg.stageId) || !Array.isArray(arg.path) || arg.path.some((part) => typeof part !== 'string' || ['__proto__', 'prototype', 'constructor'].includes(part))) throw new Error(t('plan.aBindingCanOnlyReferTo'));
      } else if (arg.kind !== 'literal' || !Object.hasOwn(arg, 'value') || Object.keys(arg).some((key) => !['kind', 'value'].includes(key))) throw new Error(t('plan.argumentsMustUseLiteralValueOr'));
    }
    seen.add(item.id);
  }
  return (value as PlanStageInput[]).map(editableStage);
}

export function batchPublishReady(plan: Plan | null | undefined, summary: PlanSummary | null | undefined): boolean {
  if (!plan || !summary || plan.status !== 'composed' || summary.planId !== plan.id || summary.planRevision !== plan.revision || summary.status !== 'succeeded' || summary.stale || !summary.publishReady || !summary.description?.trim() || !summary.backgroundSummary?.trim()) return false;
  // Verify that the visible batch lists every create/modify candidate, never reuse.
  const expected = new Map<string, string>();
  for (const stage of plan.stages) {
    if (stage.status !== 'ready') return false;
    if (stage.action !== 'reuse') {
      if (!stage.candidateVersionId || !stage.moduleTestId) return false;
      expected.set(stage.candidateVersionId, stage.moduleTestId);
    }
  }
  return expected.size === summary.candidates.length && new Set(summary.candidates.map((item) => item.versionId)).size === summary.candidates.length && summary.candidates.every((item) => expected.get(item.versionId) === item.testId);
}

export function validRepairContent(content: string): boolean {
  // UTF-16 lone surrogates cannot represent valid UTF-8 scalar values.
  return Boolean(content.trim()) && !content.includes('\0') && Array.from(content).length <= 16000 && !/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u.test(content);
}

const phaseActions: Record<string, string[]> = {
  preparing: ['cancel', 'view_progress'], running: ['cancel', 'view_progress'],
  awaiting_input: ['reply', 'open_similar'], awaiting_confirmation: ['confirm_plan', 'edit_plan'],
  reconciling: ['refresh', 'view_evidence'],
  blocked: ['retry_author', 'continue', 'retry_summary', 'view_difference'],
  ready_to_publish: ['review', 'publish'], published: ['run_version', 'edit'],
};

const reasons: Record<string, string> = {
  get intent_rejected() { return t('plan.theRequestWasNotAcceptedThe'); },
  get rate_limited() { return t('plan.theAiServiceIsRateLimited'); },
  get invalid_output() { return t('plan.theAiReplyHasAnInvalid'); },
  get budget_exhausted() { return t('plan.theBudgetIsUsedUpCurrent'); },
  get site_unreachable() { return t('plan.couldNotConnectToTheTest'); },
  get assertion_failed() { return t('plan.theResultDoesNotMatchWhat'); },
  get user_cancelled() { return t('plan.stoppedAsRequestedTheOriginalRecord'); },
  get result_unknown() { return t('plan.theResultIsNotConfirmedCheck'); },
  get missing_report() { return t('plan.theValidationReportIsMissingCheck'); },
  get snapshot_mismatch() { return t('plan.theVersionOrSettingsChangedThe'); },
  get gateway_unavailable() { return t('plan.theServiceCannotBeReachedRight'); },
  get gateway_capability_mismatch() { return t('plan.theRunEnvironmentDoesNotSupport'); },
  get locator_failed() { return t('plan.aPageElementWasNotFound'); },
};

export function planControls(plan: Plan, revision: number, contextRevision?: number) {
  const w = plan.workflow;
  const stage = plan.stages.find(s => s.status !== 'ready');
  const reason = w?.reasonCode;
  const known = !!w && w.sequence > 0 && Number.isFinite(Date.parse(w.lastProgressAt)) &&
    w.completedStages === (stage ? plan.stages.indexOf(stage) : plan.stages.length) && w.stageId === stage?.id &&
    Object.hasOwn(phaseActions, w.phase) && w.actions.every(a => phaseActions[w.phase].includes(a)) &&
    (reason === undefined || Object.hasOwn(reasons, reason));
  const current = known && w.revision === revision && w.contextRevision === contextRevision &&
    plan.baseRevision === revision && plan.contextRevision === contextRevision;
  const allows = (action: string) => current && w.actions.includes(action);
  const stopped = plan.status === 'stopped' && plan.error !== 'cancelled';
  const review = plan.status === 'draft' || plan.status === 'confirmed';
  const source = stage?.validationRunId ?? stage?.authorRunId;
  const blocked = current && w.phase === 'blocked' && w.actions.length === 1;
  const stageSource = stopped && !plan.validationRunId && blocked && !!source && source === w.runId && !!stage?.moduleTestId && stage.action !== 'reuse';
  const safeRetry = !reason || ['invalid_output', 'rate_limited', 'site_unreachable', 'locator_failed'].includes(reason);
  const difference = reason === 'assertion_failed' || !!w?.actions.includes('view_difference');
  const message = !known ? t('plan.theCurrentProgressIsNotRecognized')
    : w.phase === 'reconciling' ? (reason === 'user_cancelled' ? t('plan.cancelingWaitingForResourcesToBe') : t('plan.checkingTheResultOfThisRun')) +
      (w.delayed ? t('plan.thisHasTakenMoreThanA') : '') + t('plan.checkWhetherTheSiteChangedFirst')
    : !current ? reasons.snapshot_mismatch : reason ? reasons[reason]
    : !w.actions.length && w.phase !== 'published' ? t('plan.progressIsKeptButNoActions')
    : undefined;
  return {
    known, current, message, stage, difference,
    active: !!w && ['running', 'preparing', 'reconciling'].includes(w.phase),
    confirm: review && !reason && allows('confirm_plan'), edit: review && !reason && allows('edit_plan'),
    cancel: plan.status !== 'stopped' && plan.status !== 'done' && allows('cancel') && (!reason || reason === 'rate_limited'),
    publish: !reason && allows('publish'),
    retry: stageSource && safeRetry && allows('retry_author') && stage?.status === 'failed',
    resume: stageSource && !reason && allows('continue') && stage?.status === 'authoring' && !stage.validationRunId,
    retrySummary: blocked && safeRetry && allows('retry_summary') && plan.status === 'composed',
  };
}

export function summaryMatches(plan: Plan, summary?: PlanSummary | null) {
  return !!summary && !summary.stale && summary.planRevision === plan.revision &&
    summary.planId === plan.id && summary.runId === plan.workflow?.runId;
}

// Read sequence changes on every GET. Only evidence and permissions bind human approval.
export function batchKey(plan: Plan, summary: PlanSummary, report: string, updated: string) {
  return JSON.stringify([{ ...plan, workflow: undefined }, summary, report, updated]);
}

export function olderWorkflow(old: Plan | undefined, next: Plan | null) {
  return old && next && old.id === next.id && old.editingSessionId === next.editingSessionId &&
    old.workflow && next.workflow && next.workflow.sequence < old.workflow.sequence;
}
