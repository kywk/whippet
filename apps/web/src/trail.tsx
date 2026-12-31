import { t } from './i18n';
import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { corgiStopLabel, isActiveRun, isCustomReportPreviewRun } from './types';
import type { Run, RunActivity } from './types';
import { CheckIcon, CloseIcon } from './icons';
import { TypingDots } from './chat';
import { formatClock } from './time';

export type StageState = 'done' | 'active' | 'todo' | 'failed';
export interface Stage { key: 'author' | 'validate' | 'summary' | 'publish'; label: string; state: StageState; detail: string; at?: string; runId?: string }
export interface TrailSummary { stages: Stage[]; headline: string; step: number; running: boolean; failed: boolean; awaitingPublish: boolean }

export interface AuthorProgressStep {
  key: string;
  label: string;
  state: 'running' | 'done' | 'failed';
}

const TOOL_LABELS: Record<string, { running: string; done: string; failed: string }> = {
  read_draft: {
    get running() { return t('editor.readingTheCurrentDraft'); },
    get done() { return t('editor.readTheCurrentDraft'); },
    get failed() { return t('editor.couldNotReadTheDraft'); },
  },
  read_validation_report: {
    get running() { return t('editor.reviewingTheLatestValidationReportAnd'); },
    get done() { return t('editor.reviewedTheLatestValidationReportAnd'); },
    get failed() { return t('editor.couldNotReadTheValidationReport'); },
  },
  read_conversation_history: {
    get running() { return t('editor.reviewingTheConversationHistory'); },
    get done() { return t('editor.reviewedTheConversationHistory'); },
    get failed() { return t('editor.conversationHistoryReviewNotCompleted'); },
  },
  browser_navigate: {
    get running() { return t('editor.openingTheBrowserAndGoingTo'); },
    get done() { return t('editor.openedTheBrowserAndWentTo'); },
    get failed() { return t('editor.couldNotOpenTheTargetPage'); },
  },
  browser_snapshot: {
    get running() { return t('editor.findingInteractiveItemsOnThePage'); },
    get done() { return t('editor.foundInteractiveItemsOnThePage'); },
    get failed() { return t('editor.couldNotCaptureThePageStructure'); },
  },
  browser_click: {
    get running() { return t('editor.clickingAPageElementAndWatching'); },
    get done() { return t('editor.clickedAnElementAndObservedThe'); },
    get failed() { return t('editor.theBrowserClickDidNotSucceed'); },
  },
  browser_fill: {
    get running() { return t('editor.fillingInFormFields'); },
    get done() { return t('editor.filledInFormFields'); },
    get failed() { return t('editor.theFormCouldNotBeFilled'); },
  },
  browser_login: {
    get running() { return t('editor.signingInWithAWorkspaceRole'); },
    get done() { return t('editor.signedInWithAWorkspaceRole'); },
    get failed() { return t('editor.roleSignInDidNotSucceed'); },
  },
  update_draft: {
    get running() { return t('editor.startingAPlaywrightTrialRunTo'); },
    get done() { return t('editor.finishedTheTrialRunOfThe'); },
    get failed() { return t('editor.theCandidateDraftDidNotPass'); },
  },
  request_validation: {
    get running() { return t('editor.addingToTheFormalValidationQueue'); },
    get done() { return t('editor.addedToTheFormalValidationQueue'); },
    get failed() { return t('editor.couldNotAddToTheValidation'); },
  },
  unknown: {
    get running() { return t('editor.runningASupportingAction'); },
    get done() { return t('editor.finishedASupportingAction'); },
    get failed() { return t('editor.actionNotSupportedSkipped'); },
  },
};

export function parseAuthorProgress(events?: string[], mode: 'edit' | 'workspace' = 'edit'): { headline: string; steps: AuthorProgressStep[] } {
  const defaultHeadline = mode === 'workspace' ? t('editor.aiIsAnalyzingTheRequestAnd') : t('editor.aiIsAnalyzingTheRequestAnd2');
  if (!events || events.length === 0) {
    return { headline: defaultHeadline, steps: [] };
  }
  const map = new Map<string, AuthorProgressStep>();
  for (const raw of events) {
    const match = /^author:(model|tool):(\d+):(?:([a-z_]+):)?(started|succeeded|failed|heartbeat)$/.exec(raw);
    if (!match) continue;
    const [, kind, indexStr, toolName, status] = match;
    const index = Number(indexStr);
    const key = kind === 'model' ? `model:${index}` : `tool:${index}:${toolName ?? 'unknown'}`;
    const state: 'running' | 'done' | 'failed' = status === 'succeeded' ? 'done' : status === 'failed' ? 'failed' : 'running';
    let label: string;
    if (kind === 'model') {
      if (state === 'running') {
        label = index === 1
          ? (mode === 'workspace' ? t('editor.aiIsAnalyzingTheSiteRequest') : t('editor.aiIsAnalyzingTheTestRequest'))
          : t('editor.aiIsAnalyzingWhatItFound', { index });
      } else if (state === 'done') {
        label = index === 1 ? t('editor.finishedTheFirstAnalysisAndStep') : t('editor.finishedAnalysisAndDecisionForRound', { index });
      } else {
        label = t('editor.modelReasoningWasInterruptedInRound', { index });
      }
    } else {
      const labels = TOOL_LABELS[toolName ?? 'unknown'] ?? TOOL_LABELS.unknown;
      label = labels[state];
    }
    map.set(key, { key, label, state });
  }
  const steps = Array.from(map.values());
  const runningStep = [...steps].reverse().find((s) => s.state === 'running');
  const lastStep = steps[steps.length - 1];
  const headline = runningStep
    ? runningStep.label
    : lastStep
      ? (mode === 'workspace' ? t('editor.aiIsPreparingTheSetupProposal') : t('editor.aiIsCollectingTheTrialResults'))
      : defaultHeadline;
  return { headline, steps };
}

export function AuthorLiveStatus({ run, mode = 'edit' }: { run?: Run; mode?: 'edit' | 'workspace' }) {
  const external = run?.authorEngine === 'external';
  const { headline, steps } = external ? { headline: '', steps: [] } : parseAuthorProgress(run?.progressEvents, mode);
  const [elapsedSec, setElapsedSec] = useState(0);
  const startIso = run?.startedAt ?? run?.createdAt;
  useEffect(() => {
    if (!startIso) {
      setElapsedSec(0);
      return;
    }
    const startMs = Date.parse(startIso);
    if (Number.isNaN(startMs)) return;
    const tick = () => setElapsedSec(Math.max(0, Math.floor((Date.now() - startMs) / 1000)));
    tick();
    const id = setInterval(tick, 1000);
    return () => clearInterval(id);
  }, [startIso]);

  const statusText = !run ? t('editor.syncingTaskStatus')
    : external ? run.status === 'queued' || run.status === 'dispatched' ? t('editor.waitingForAnExternalAssistantTo')
      : run.status === 'running' || run.status === 'collecting' ? t('editor.theExternalAssistantIsWorkingOn')
        : t('editor.syncingTaskStatus')
      : run.status === 'queued' ? t('editor.queuedWaitingToStart')
        : run.status === 'dispatched' && steps.length === 0 ? t('editor.preparingTheRunEnvironment')
          : headline;

  return <div className="author-live-status">
    <div className="author-live-head">
      <span className="pending-line"><TypingDots /><strong aria-live="polite">{statusText}</strong></span>
      <span className="author-live-meta">
        <span className="live-conn-dot" aria-hidden="true" />{external ? t('editor.taskTimeline') : t('editor.connectionIsActive')}{elapsedSec > 0 ? ` · ${elapsedSec}s` : ''}
      </span>
    </div>
    {steps.length > 0 ? <ol className="author-live-steps" aria-label={t('editor.aiStepsAndAnalysis')}>
      {steps.slice(-6).map((step) => <li key={step.key} className={`author-step ${step.state}`}>
        <span className="author-step-icon" aria-hidden="true">
          {step.state === 'done' ? <CheckIcon /> : step.state === 'failed' ? <CloseIcon /> : <span className="step-pulse" />}
        </span>
        <span className="author-step-text">{step.label}</span>
      </li>)}
    </ol> : null}
  </div>;
}

const BAD = ['failed', 'cancelled', 'timed_out', 'interrupted'];
const byNewest = (a: RunActivity, b: RunActivity) => Date.parse(b.createdAt) - Date.parse(a.createdAt);
const stamp = (run?: RunActivity) => run ? run.finishedAt ?? run.startedAt ?? run.createdAt : undefined;

function stateOf(run: RunActivity | undefined): StageState {
  if (!run) return 'todo';
  if (isActiveRun(run)) return 'active';
  return run.status === 'succeeded' ? 'done' : 'failed';
}

/**
 * 由 Run 紀錄推導一次編輯週期目前停在哪一站。只是畫面摘要：
 * 發佈資格仍以 Server 的驗證、報告與摘要判定為準。
 */
export function trailFromRuns(runs: RunActivity[], session: { id?: string; draftRevision?: number; latestTurnChangedDraft?: boolean }): TrailSummary {
  const own = runs.filter((run) => !session.id || run.editingSessionId === session.id).sort(byNewest);
  const author = own.find((run) => run.kind === 'author' && run.authorMode !== 'summary');
  const validation = own.find((run) => run.kind === 'validation' && !isCustomReportPreviewRun(run) && (session.draftRevision == null || run.draftRevision === session.draftRevision));
  const summary = own.find((run) => run.kind === 'author' && run.authorMode === 'summary' && (!validation || Date.parse(run.createdAt) >= Date.parse(validation.createdAt)));
  if (author?.authorPartial && (!validation || Date.parse(validation.createdAt) <= Date.parse(author.createdAt))) {
    const stages: Stage[] = [
      { key: 'author', label: t('editor.draft'), state: 'todo', detail: author.authorPartial.reason === 'checkpoint_saved' ? t('editor.candidateSavedReviewTheRemainingWork') : t('editor.budgetUsedUpPartialResultsKept'), runId: author.id, at: stamp(author) },
      { key: 'validate', label: t('common.validation'), state: 'todo', detail: t('editor.aTrialRunDoesNotCount') },
      { key: 'summary', label: t('editor.summary'), state: 'todo', detail: t('editor.waitingForFormalValidation') },
      { key: 'publish', label: t('editor.publish2'), state: 'todo', detail: t('editor.aPartialResultCannotBePublished') },
    ];
    return { stages, headline: t('editor.partlyFinishedWaitingToContinue'), step: 1, running: false, failed: false, awaitingPublish: false };
  }
  const aState = stateOf(author);
  const vState = validation ? stateOf(validation) : 'todo';
  const sState = validation?.status === 'succeeded' ? stateOf(summary) : 'todo';
  const publishReady = sState === 'done';
  const conversationalReply = aState === 'done' && (author?.authorRepliedOnly || session.latestTurnChangedDraft === false);
  const activeAuthorProgress = aState === 'active' && author?.authorEngine !== 'external' ? parseAuthorProgress(author?.progressEvents, 'edit').headline : undefined;
  const externalAuthorDetail = author?.status === 'queued' || author?.status === 'dispatched' ? t('editor.waitingForAnExternalAssistantTo2')
    : author?.status === 'running' || author?.status === 'collecting' ? t('editor.theExternalAssistantIsWorkingOn2')
      : author?.status === 'cancelling' ? corgiStopLabel(author) ?? t('common.canceling') : undefined;
  const stages: Stage[] = [
    { key: 'author', label: t('editor.draft'), state: author ? aState : 'done', detail: !author ? t('editor.scriptSaved') : aState === 'active' ? (externalAuthorDetail ?? activeAuthorProgress ?? t('editor.aiIsAnalyzingAndRunningA')) : aState === 'done' ? (conversationalReply ? t('editor.aiRepliedAndTheDraftIs') : author.authorEngine === 'external' ? t('editor.theExternalAssistantFinishedReviewThe') : t('editor.trialRunDoneAppliedToThe')) : t('editor.didNotSucceed'), at: stamp(author), runId: author?.id },
    { key: 'validate', label: t('common.validation'), state: vState, detail: !validation ? t('editor.currentDraftNotValidatedYet') : vState === 'active' ? t('editor.runningTheScriptForReal') : vState === 'done' ? t('editor.validationPassedReportSaved') : t('common.validationFailed'), at: stamp(validation), runId: validation?.id },
    { key: 'summary', label: t('editor.summary'), state: sState, detail: corgiStopLabel(summary) ?? (sState === 'todo' ? t('editor.generatedAutomaticallyAfterValidationPasses') : sState === 'active' ? summary?.authorEngine === 'external' ? summary.status === 'queued' || summary.status === 'dispatched' ? t('editor.waitingForAnExternalAssistantTo2') : t('editor.theExternalAssistantIsWritingThe') : t('editor.aiIsWritingTheAcceptanceSummary') : sState === 'done' ? t('editor.versionNotesAreReady') : t('editor.theSummaryDidNotSucceedYou')), at: stamp(summary), runId: summary?.id },
    { key: 'publish', label: t('editor.publish2'), state: publishReady ? 'active' : 'todo', detail: publishReady ? t('editor.checkThePublishingRequirements') : t('editor.aiNeverPublishesAutomatically'), at: undefined },
  ];
  // 若改稿正在進行，後面各站都屬於舊 revision，一律退回待辦。
  if (aState === 'active') for (const stage of stages.slice(1)) { stage.state = 'todo'; stage.at = undefined; stage.runId = undefined; stage.detail = stage.key === 'publish' ? t('editor.aiNeverPublishesAutomatically') : stage.key === 'summary' ? t('editor.generatedAutomaticallyAfterValidationPasses') : t('editor.validatesAfterDraftingIsDone'); }
  const failedStage = stages.find((stage) => stage.state === 'failed');
  const activeIndex = stages.findIndex((stage) => stage.state === 'active');
  const nextIndex = stages.findIndex((stage) => stage.state === 'todo');
  const step = failedStage ? stages.indexOf(failedStage) + 1 : activeIndex >= 0 ? activeIndex + 1 : nextIndex >= 0 ? nextIndex + 1 : 4;
  const running = stages.some((stage) => stage.state === 'active' && stage.key !== 'publish');
  const headline = failedStage ? t('editor.didNotSucceed2', { label: failedStage.label }) : running ? t('editor.inProgress2', { label: stages[activeIndex].label }) : publishReady ? t('editor.summaryDoneCheckWhetherItIs') : validation?.status === 'succeeded' ? t('editor.validationPassedGeneratingSummary') : conversationalReply ? t('editor.aiRepliedAndTheDraftIs') : author ? t('editor.draftDoneWaitingForValidation') : t('editor.draftInProgress');
  return { stages, headline: corgiStopLabel(author) ?? corgiStopLabel(summary) ?? headline, step, running, failed: Boolean(failedStage), awaitingPublish: publishReady && !failedStage };
}

export const publishedTrail = (): Stage[] => (['author', 'validate', 'summary', 'publish'] as const).map((key, index) => ({ key, label: [t('editor.draft'), t('common.validation'), t('editor.summary'), t('editor.publish2')][index], state: 'done' as const, detail: '' }));

export function isBadStatus(status: string): boolean { return BAD.includes(status); }

/** 左欄用的四段迷你軌跡。 */
export function MiniTrail({ stages, bad }: { stages: Stage[]; bad?: boolean }) {
  return <span className={`mini-trail${bad ? ' bad' : ''}`} aria-hidden="true">{stages.map((stage) => <span key={stage.key} className={`seg ${stage.state}`} />)}</span>;
}

/** 對話中的「貨態軌跡」卡：一輪工作停在哪一站、各站時間與下一步。 */
export function TrailCard({ trail, title = t('editor.progressInThisRound'), footer, compact = false }: { trail: TrailSummary; title?: string; footer?: ReactNode; compact?: boolean }) {
  const body = <ol className="trail-stations">
    {trail.stages.map((stage, index) => <li key={stage.key} className={`station ${stage.state}`} aria-current={stage.state === 'active' ? 'step' : undefined}>
      <span className="node" aria-hidden="true">{stage.state === 'done' ? <CheckIcon /> : stage.state === 'failed' ? <CloseIcon /> : index + 1}</span>
      <span className="station-main"><strong>{stage.state === 'active' && stage.key !== 'publish' ? t('editor.inProgress3', { label: stage.label }) : stage.state === 'failed' ? t('editor.didNotSucceed2', { label: stage.label }) : stage.label}</strong><small>{stage.detail}</small></span>
      <time className="station-time">{formatClock(stage.at) || '—'}</time>
    </li>)}
  </ol>;
  return <section className={`artifact trail-card ${trail.running ? 'is-running' : ''} ${trail.failed ? 'is-failed' : ''}`} aria-label={title}>
    <header className="artifact-head">
      <strong>{title}</strong>
      <span aria-live="polite" className="ds-status" data-tone={trail.failed ? 'danger' : trail.running ? 'warning' : trail.awaitingPublish ? 'success' : undefined}>{t('editor.stepOf4', { headline: trail.headline, step: trail.step })}</span>
    </header>
    {compact ? <details className="trail-collapse"><summary>{t('editor.showAllSteps')}</summary>{body}</details> : body}
    {footer ? <footer className="artifact-foot">{footer}</footer> : null}
  </section>;
}
