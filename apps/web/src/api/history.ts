import { t } from '../i18n';
import { corgiStopLabel, HISTORY_PAGE_SIZE, matchesRunHistoryScope, RUN_SUMMARY_BATCH_SIZE, WORKSPACE_FORMAL_RUN_PAGE_SIZE } from '../types';
import type {
  HistoryPage, RunActivity, VersionSummary, WorkspaceNamedRunActivity, WorkspaceRunActivity,
  ModuleMetadata, AuthorPartial, Run, RunArtifact, Version, WhippetApi,
} from '../types';
import { ApiError } from './errors';
import {
  record, string, optionalString, revision, parseStatus, parseAuthorEngine, parseWorkspaceSnapshot,
  bool, nullableString, array, choice, parseMessageText, parseNotices, items,
} from './parse';
import type { Request } from './transport';

// Activity summaries page through the entire workspace, unlike history
// pages fetched on demand. Use the server's upper bound for this walk.
const ACTIVITY_PAGE_SIZE = 100;

function parseAuthorPartial(value: unknown): AuthorPartial {
  const data = record(value);
  const nextStep = string(data.nextStep);
  if (!nextStep.trim() || new TextEncoder().encode(nextStep).length > 8192) throw new ApiError(t('api.theNextStepInThePartial'), 'INVALID_RESPONSE');
  let checkpoint: AuthorPartial['checkpoint'];
  if (data.checkpoint != null) {
    const item = record(data.checkpoint);
    const scriptHash = string(item.scriptHash);
    if (!/^[a-f0-9]{64}$/.test(scriptHash) || item.selfTestPassed !== true) throw new ApiError(t('api.theCheckpointInThePartialResult'), 'INVALID_RESPONSE');
    const moduleHash = Object.hasOwn(item, 'moduleHash') ? string(item.moduleHash) : undefined;
    if (moduleHash !== undefined && !/^[a-f0-9]{64}$/.test(moduleHash)) throw new ApiError(t('api.theModuleCheckpointHasAnInvalid'), 'INVALID_RESPONSE');
    checkpoint = { scriptHash, ...(moduleHash ? { moduleHash } : {}), selfTestPassed: true };
  }
  const reason = choice(data.reason, ['budget_exhausted', 'checkpoint_saved'] as const);
  if (reason === 'checkpoint_saved' && !checkpoint?.moduleHash) throw new ApiError(t('api.theModuleCheckpointIsMissingCandidate'), 'INVALID_RESPONSE');
  return { reason, nextStep, notices: parseNotices(data.notices), checkpoint,
    appliedRevision: data.appliedRevision == null ? undefined : revision(data.appliedRevision) };
}

function parseRunActivityFields(data: Record<string, unknown>): Omit<RunActivity, 'testId' | 'authorPartial'> {
  if (data.kind !== 'run' && data.kind !== 'validation' && data.kind !== 'author' && data.kind !== 'workspace_login_verification') {
    throw new ApiError(t('api.theApiRunKindHasAn'), 'INVALID_RESPONSE');
  }
  if (data.authorMode != null && data.authorMode !== 'edit' && data.authorMode !== 'summary' && data.authorMode !== 'workspace') throw new ApiError(t('api.authormodeHasAnInvalidFormat'), 'INVALID_RESPONSE');
  return {
    id: string(data.id), status: parseStatus(data.status), error: optionalString(data.error), errorCode: optionalString(data.errorCode),
    createdAt: string(data.createdAt), startedAt: optionalString(data.startedAt),
    finishedAt: optionalString(data.finishedAt),
    reportUrl: optionalString(data.reportUrl),
    customReportEnabled: data.customReportEnabled == null ? undefined : bool(data.customReportEnabled),
    kind: data.kind as RunActivity['kind'],
    draftRevision: data.draftRevision == null ? undefined : revision(data.draftRevision),
    editingSessionId: optionalString(data.editingSessionId) ?? null,
    authorMode: data.authorMode as RunActivity['authorMode'],
    authorRepliedOnly: data.authorRepliedOnly === true,
    authorEngine: parseAuthorEngine(data.authorEngine),
    progressEvents: data.progressEvents == null ? undefined : array(data.progressEvents, string),
  };
}

function parseWorkspaceRunActivity(value: unknown): WorkspaceRunActivity {
  const data = record(value);
  const partial = data.authorPartial == null ? undefined : record(data.authorPartial);
  const run: WorkspaceRunActivity = {
    ...parseRunActivityFields(data),
    testId: string(data.testId),
    authorPartial: partial && { reason: choice(partial.reason, ['budget_exhausted', 'checkpoint_saved'] as const) },
  };
  // Workspace projections only expose known stop states, never a Run diagnostic.
  if (!corgiStopLabel(run)) { delete run.error; delete run.errorCode; }
  return run;
}

function parseWorkspaceNamedRunActivity(value: unknown): WorkspaceNamedRunActivity {
  return { ...parseWorkspaceRunActivity(value), testName: string(record(value).testName) };
}

function activityRows(data: Record<string, unknown>) {
  const testIds = array(data.testIds, string);
  const ids = new Set(testIds);
  const items = array(data.items, parseWorkspaceRunActivity);
  if (ids.size !== testIds.length || items.some((run) => !ids.has(run.testId))) {
    throw new ApiError(t('api.theTestIdInTheWorkspace'), 'INVALID_RESPONSE');
  }
  return { testIds, items };
}

export function parseRun(value: unknown): Run {
  const data = record(value);
  return {
    ...parseRunActivityFields(data),
    testId: nullableString(data.testId), workspaceId: string(data.workspaceId),
    versionId: optionalString(data.versionId), feedbackReportUrl: optionalString(data.feedbackReportUrl),
    customReportUrl: optionalString(data.customReportUrl),
    customReportStatus: optionalString(data.customReportStatus),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    authorPartial: data.authorPartial == null ? undefined : parseAuthorPartial(data.authorPartial),
    authorPartialReason: data.authorPartialReason == null ? undefined : choice(data.authorPartialReason, ['budget_exhausted', 'checkpoint_saved'] as const),
  };
}

export function parseModule(value: unknown): ModuleMetadata {
  const data = record(value);
  return { slug: string(data.slug), moduleKind: choice(data.moduleKind, ['setup', 'step', 'page'] as const),
    exportName: string(data.exportName), signature: string(data.signature), inputs: string(data.inputs), returns: string(data.returns),
    preconditions: string(data.preconditions), postconditions: string(data.postconditions), harness: string(data.harness) };
}

export function parseVersion(value: unknown): Version {
  const data = record(value);
  return {
    id: string(data.id), testId: string(data.testId), revision: revision(data.revision),
    script: string(data.script), createdAt: string(data.createdAt),
    validationRunId: nullableString(data.validationRunId),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    description: string(data.description), backgroundSummary: string(data.backgroundSummary),
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string),
    summaryRunId: nullableString(data.summaryRunId), editingSessionId: nullableString(data.editingSessionId),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    hasCustomReport: data.hasCustomReport == null ? undefined : bool(data.hasCustomReport),
    customReportPreviewId: optionalString(data.customReportPreviewId),
  };
}

function parseVersionSummary(value: unknown): VersionSummary {
  const data = record(value);
  return {
    id: string(data.id), testId: string(data.testId), revision: revision(data.revision),
    createdAt: string(data.createdAt), validationRunId: nullableString(data.validationRunId),
    description: string(data.description),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
    previousVersionId: nullableString(data.previousVersionId),
    hasCustomReport: data.hasCustomReport == null ? undefined : bool(data.hasCustomReport),
  };
}

function parseRunArtifact(value: unknown): RunArtifact {
  const data = record(value);
  if (typeof data.size !== 'number' || !Number.isSafeInteger(data.size) || data.size < 0) {
    throw new ApiError(t('api.theAttachmentSizeHasAnInvalid'), 'INVALID_RESPONSE');
  }
  return { name: string(data.name), kind: optionalString(data.kind), size: data.size, contentType: string(data.contentType), url: string(data.url) };
}

function historyPage<T extends { testId: string | null }>(value: unknown, parse: (item: unknown) => T, testId: string, after?: string): HistoryPage<T> {
  const data = record(value);
  const nextAfter = nullableString(data.nextAfter);
  const entries = array(data.items, parse);
  if (nextAfter === '' || nextAfter === after || entries.some((entry) => entry.testId !== testId)) {
    throw new ApiError(t('api.theHistoryBelongsToADifferent'), 'INVALID_RESPONSE');
  }
  return { items: entries, nextAfter };
}

type HistoryApi = Pick<WhippetApi,
  | 'listRuns' | 'listRunSummaries' | 'listWorkspaceRunActivity' | 'getWorkspaceActivitySnapshot'
  | 'getWorkspaceActivityChanges' | 'listWorkspaceFormalRuns' | 'getRun' | 'getRunEvidence'
  | 'getRunArtifacts' | 'listVersions' | 'listVersionSummaries' | 'getVersion'
  | 'getVersionConversation'
>;

export function createHistoryApi(request: Request): HistoryApi {
  const id = encodeURIComponent;
  return {
    async listRuns(testId, signal) {
      return items(await request(`/tests/${id(testId)}/runs`, 'GET', signal), parseRun);
    },
    async listRunSummaries(testId, query, signal) {
      const search = new URLSearchParams({ view: 'summary' });
      if ('ids' in query) {
        if (query.ids.length === 0 || query.ids.length > RUN_SUMMARY_BATCH_SIZE) throw new ApiError(t('api.theNumberOfRunsRequestedIn'), 'INVALID_REQUEST');
        search.set('ids', query.ids.join(','));
        const page = historyPage(await request(`/tests/${id(testId)}/runs?${search}`, 'GET', signal), parseRun, testId);
        const requested = new Set(query.ids);
        if (page.nextAfter !== null || page.items.some((run) => !requested.has(run.id))) throw new ApiError(t('api.theRunBatchResponseDoesNot'), 'INVALID_RESPONSE');
        return page;
      }
      search.set('limit', String(HISTORY_PAGE_SIZE));
      if (query.after !== undefined) search.set('after', query.after);
      if (query.active) search.set('active', 'true');
      if (query.scope) search.set('scope', query.scope);
      if (query.scope === 'editing' && query.editingSessionId !== undefined) search.set('editingSessionId', query.editingSessionId);
      const page = historyPage(await request(`/tests/${id(testId)}/runs?${search}`, 'GET', signal), parseRun, testId, query.after);
      const scope = query.scope ? query : undefined;
      if (scope && page.items.some((run) => !matchesRunHistoryScope(run, scope))) {
        throw new ApiError(t('api.theRunPageResponseCoversA'), 'INVALID_RESPONSE');
      }
      return page;
    },
    async listWorkspaceRunActivity(workspaceId, testIds, signal) {
      if (testIds?.length === 0) return [];
      const query = new URLSearchParams(testIds?.map(testId => ['testId', testId]));
      const suffix = query.size ? `?${query}` : '';
      return items(await request(`/workspaces/${id(workspaceId)}/run-activity${suffix}`, 'GET', signal, undefined, false, 200), parseWorkspaceRunActivity);
    },
    async getWorkspaceActivitySnapshot(workspaceId, after, signal) {
      const search = new URLSearchParams({ view: 'summary', limit: String(ACTIVITY_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal));
      const page = activityRows(data);
      const cursor = nullableString(data.cursor);
      const nextAfter = nullableString(data.nextAfter);
      if ((after === undefined ? !cursor : cursor !== null) ||
          (nextAfter !== null && (nextAfter === after || nextAfter !== page.testIds.at(-1)))) {
        throw new ApiError(t('api.theWorkspaceActivityPageInformationDoes'), 'INVALID_RESPONSE');
      }
      return { ...page, cursor, nextAfter };
    },
    async getWorkspaceActivityChanges(workspaceId, cursor, signal) {
      const search = new URLSearchParams({ view: 'changes', limit: String(ACTIVITY_PAGE_SIZE), cursor });
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal, undefined, false, 200, undefined, 'low'));
      const page = activityRows(data);
      const nextCursor = string(data.cursor);
      const completed = array(data.completed, parseWorkspaceNamedRunActivity);
      const ids = new Set(page.testIds);
      if (typeof data.hasMore !== 'boolean' || typeof data.formalChanged !== 'boolean' ||
          !nextCursor || (data.hasMore && nextCursor === cursor) || completed.some((run) => !ids.has(run.testId))) {
        throw new ApiError(t('api.theWorkspaceActivityChangeResponseDoes'), 'INVALID_RESPONSE');
      }
      return { ...page, completed, formalChanged: data.formalChanged, cursor: nextCursor, hasMore: data.hasMore };
    },
    async listWorkspaceFormalRuns(workspaceId, after, signal) {
      const search = new URLSearchParams({ view: 'formal', limit: String(WORKSPACE_FORMAL_RUN_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      const data = record(await request(`/workspaces/${id(workspaceId)}/run-activity?${search}`, 'GET', signal));
      const nextAfter = nullableString(data.nextAfter);
      const items = array(data.items, parseWorkspaceNamedRunActivity);
      const metrics = record(data.weekly);
      const weekly = { total: revision(metrics.total), passed: revision(metrics.passed), unsuccessful: revision(metrics.unsuccessful) };
      if (items.some((run) => run.kind !== 'run') || items.length > WORKSPACE_FORMAL_RUN_PAGE_SIZE ||
          (nextAfter !== null && (nextAfter === after || nextAfter !== items.at(-1)?.id)) || weekly.passed + weekly.unsuccessful > weekly.total) {
        throw new ApiError(t('api.thePublishedRunPagesOrStatistics'), 'INVALID_RESPONSE');
      }
      return { items, nextAfter, weekly };
    },
    async getRun(runId, signal, workspaceId) {
      const suffix = workspaceId === undefined ? '' : `?${new URLSearchParams({ workspaceId })}`;
      return parseRun(await request(`/runs/${id(runId)}${suffix}`, 'GET', signal));
    },
    // AA-11 (independent block): formal evidence of a delegated validation run.
    async getRunEvidence(runId, signal) {
      const d = record(await request(`/runs/${id(runId)}/evidence`, 'GET', signal));
      const ev = d.evidence == null ? undefined : record(d.evidence);
      const test = (x: unknown) => { const o = record(x); return { id: string(o.id), status: string(o.status), assertions: array(o.assertions ?? [], (a) => { const p = record(a); return { id: string(p.id), status: string(p.status) }; }) }; };
      return {
        runId: string(d.runId), delegated: d.delegated === true,
        evidence: ev ? { status: choice(ev.status, ['accepted', 'failed', 'rejected', 'stale', 'requires_recheck'] as const), reason: optionalString(ev.reason) ?? '', reportedStatus: optionalString(ev.reportedStatus) ?? '',
          revision: Number(ev.revision), instanceId: string(ev.instanceId), invalidated: optionalString(ev.invalidated) ?? '', createdAt: string(ev.createdAt), tests: array(ev.tests ?? [], test) } : undefined,
        recheck: d.recheck == null ? undefined : { runId: string(record(d.recheck).runId), status: string(record(d.recheck).status) },
        artifacts: array(d.artifacts ?? [], (x) => { const o = record(x); return { id: string(o.id), kind: string(o.kind), bytes: Number(o.bytes), state: string(o.state) }; }),
        evidenceAllowsPublish: d.evidenceAllowsPublish === true, blockedReason: optionalString(d.blockedReason) ?? '',
      };
    },
    async getRunArtifacts(runId, signal) {
      return items(await request(`/runs/${id(runId)}/artifacts`, 'GET', signal), parseRunArtifact);
    },
    async listVersions(testId, signal) {
      return items(await request(`/tests/${id(testId)}/versions`, 'GET', signal), parseVersion);
    },
    async listVersionSummaries(testId, after, signal) {
      const search = new URLSearchParams({ view: 'summary', limit: String(HISTORY_PAGE_SIZE) });
      if (after !== undefined) search.set('after', after);
      return historyPage(await request(`/tests/${id(testId)}/versions?${search}`, 'GET', signal), parseVersionSummary, testId, after);
    },
    async getVersion(testId, versionId, signal) {
      const version = parseVersion(await request(`/tests/${id(testId)}/versions/${id(versionId)}`, 'GET', signal));
      if (version.testId !== testId || version.id !== versionId) throw new ApiError(t('api.theVersionDetailsDoNotMatch'), 'INVALID_RESPONSE');
      return version;
    },
    async getVersionConversation(testId, versionId, after, signal) {
      const query = after === null ? '' : `?after=${encodeURIComponent(after)}`;
      const data = record(await request(`/tests/${id(testId)}/versions/${id(versionId)}/conversation${query}`, 'GET', signal));
      const nextCursor = nullableString(data.nextCursor);
      if (data.testId !== testId || data.versionId !== versionId || (nextCursor !== null && (!/^[1-9]\d{0,18}$/.test(nextCursor) || nextCursor === after))) {
        throw new ApiError(t('api.theConversationBelongsToADifferent'), 'INVALID_RESPONSE');
      }
      return { messages: array(data.messages, (value) => parseMessageText(record(value))), nextCursor };
    },
  };
}
