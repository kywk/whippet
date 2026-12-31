import { t } from './i18n';
import { progressEvent } from './api/progress';
import { validRepairContent, editableStage } from './plan';
import { SITE_ROLES } from './types';
import type {
  SimilarTestSuggestion, ConversationCursor, ConversationPage, ConversationPageMessage,
  CustomReportPreview, CustomReportSettings, DraftCustomReportState, StageRetry, Plan, PlanStage,
  PlanSummary, StageArgument, JsonValue, CatalogItem, AcceptanceSummary, ActiveEditingSession,
  Conversation, DevUser, Draft, EditingSession, Test, WhippetApi,
} from './types';
import { ApiError } from './api/errors';
import {
  record, string, optionalString, revision, parseStatus, parseWorkspaceSnapshot, bool, nullableString,
  array, choice, parseMessageMetadata, parseMessage, items,
} from './api/parse';
import { createTransport } from './api/transport';
import { createMessages } from './api/messages';
import { parseRun, parseModule, parseVersion, createHistoryApi } from './api/history';
import { createWorkspaceApi } from './api/workspace';
import { createAgentsApi } from './api/agents';

export { ApiError, errorMessage } from './api/errors';
export { isProtectedCredentialTransport } from './api/transport';
export type { MessageProgress } from './api/messages';

function parseApproval(value: unknown) {
  const data = record(value);
  return { approvalId: string(data.approvalId), approvalExpiresAt: string(data.approvalExpiresAt) };
}

function parseUser(value: unknown): DevUser {
  const data = record(value);
  const permissions = record(data.permissions);
  return {
    id: string(data.id), name: string(data.name), role: choice(data.role, SITE_ROLES),
    permissions: {
      createWorkspace: bool(permissions.createWorkspace),
      manageUsers: bool(permissions.manageUsers),
      manageSuperAdmins: bool(permissions.manageSuperAdmins),
      manageSiteWorkspaces: permissions.manageSiteWorkspaces === undefined ? false : bool(permissions.manageSiteWorkspaces),
      manageSiteRoles: permissions.manageSiteRoles === undefined ? false : bool(permissions.manageSiteRoles),
      manageExecutionNodes: permissions.manageExecutionNodes === undefined ? false : bool(permissions.manageExecutionNodes),
    },
  };
}

function parseTest(value: unknown): Test {
  const data = record(value);
  return {
    id: string(data.id), workspaceId: string(data.workspaceId), name: string(data.name),
    slug: data.kind === 'module' ? string(data.slug) : optionalString(data.slug),
    kind: data.kind == null ? 'test' : choice(data.kind, ['test', 'module', 'usecase'] as const),
    description: optionalString(data.description) ?? '',
    tags: array(data.tags, string),
    metadataRevision: data.metadataRevision == null ? undefined : revision(data.metadataRevision),
    publishedVersionId: optionalString(data.publishedVersionId) || null,
    activeEditingSession: data.activeEditingSession === undefined ? undefined : data.activeEditingSession === null ? null : parseActiveSession(data.activeEditingSession),
    deleted: data.deleted === true,
    archived: data.archived === true,
  };
}

function parsePlanStage(value: unknown): PlanStage {
  const data = record(value);
  const split = data.decomposition == null ? undefined : record(data.decomposition);
  const budget = split ? record(split.budget) : undefined;
  const decomposition = split && budget ? { sourceStageId: string(split.sourceStageId), ordinal: revision(split.ordinal), count: revision(split.count), budget: {
    maxModelRequests: revision(budget.maxModelRequests), maxToolCalls: revision(budget.maxToolCalls), maxDurationMs: revision(budget.maxDurationMs),
    ...(budget.maxOutputTokens == null ? {} : { maxOutputTokens: revision(budget.maxOutputTokens) }) } } : undefined;
  if (decomposition && (decomposition.count !== 2 || decomposition.ordinal < 1 || decomposition.ordinal > decomposition.count || decomposition.budget.maxModelRequests < 1 || decomposition.budget.maxDurationMs < 1)) throw new ApiError(t('api.theStageSplitBudgetHasAn'), 'INVALID_RESPONSE');
  const module = data.module == null ? undefined : record(data.module);
  const args = Object.fromEntries(Object.entries(record(data.args)).map(([key, value]) => {
    const arg = record(value);
    const kind = choice(arg.kind, ['literal', 'binding'] as const);
    if (kind === 'literal' && !Object.hasOwn(arg, 'value')) throw new ApiError(t('api.theStageLiteralHasNoValue'), 'INVALID_RESPONSE');
    const parsed: StageArgument = kind === 'literal' ? { kind, value: arg.value as JsonValue } : { kind, stageId: string(arg.stageId), path: array(arg.path, string) };
    return [key, parsed];
  }));
  return { id: string(data.id), title: string(data.title), decomposition, action: choice(data.action, ['reuse', 'modify', 'create'] as const),
    status: choice(data.status, ['pending', 'authoring', 'validating', 'ready', 'failed'] as const),
    moduleTestId: optionalString(data.moduleTestId), moduleVersionId: optionalString(data.moduleVersionId),
    module: module ? { slug: string(module.slug), moduleKind: choice(module.moduleKind, ['setup', 'step', 'page'] as const), description: string(module.description) } : undefined,
    args, bind: optionalString(data.bind), draftRevision: data.draftRevision == null ? undefined : revision(data.draftRevision),
    candidateVersionId: optionalString(data.candidateVersionId), authorRunId: optionalString(data.authorRunId), validationRunId: optionalString(data.validationRunId), error: optionalString(data.error) };
}
function parseStageRetry(value: unknown): StageRetry {
  const data = record(value);
  const eligible = bool(data.eligible);
  const reason = data.reason === null ? null : choice(data.reason, ['plan_not_stopped', 'stage_not_retryable', 'cancelled', 'source_unavailable', 'session_closed', 'reclaim_pending', 'snapshot_mismatch', 'prior_stage_invalid', 'scope_unavailable', 'split_budget_reserved'] as const);
  const planRevision = revision(data.planRevision);
  const raw = data.source === null ? null : record(data.source);
  const source = raw && { moduleTestId: string(raw.moduleTestId), editingSessionId: string(raw.editingSessionId), moduleRevision: revision(raw.moduleRevision), moduleContextRevision: revision(raw.moduleContextRevision), authorRunId: string(raw.authorRunId), authorStatus: parseStatus(raw.authorStatus), validationRunId: nullableString(raw.validationRunId), validationStatus: raw.validationStatus === null ? null : parseStatus(raw.validationStatus), reclaimed: bool(raw.reclaimed) };
  const failed = (status: string | null) => status === 'failed' || status === 'timed_out';
  if (planRevision < 1 || (source && (source.moduleRevision < 1 || !source.moduleTestId || !source.editingSessionId || !source.authorRunId || ((source.validationRunId === null) !== (source.validationStatus === null)))) || (eligible ? reason !== null || !source || !source.reclaimed || !(failed(source.authorStatus) || (source.authorStatus === 'succeeded' && failed(source.validationStatus))) : reason === null)) throw new ApiError(t('api.theStageRetryEligibilityResponseDoes'), 'INVALID_RESPONSE');
  return { eligible, reason, planRevision, source };
}
function parsePlan(value: unknown): Plan {
  const data = record(value);
  const stages = array(data.stages, parsePlanStage);
  const w = data.workflow == null ? undefined : record(data.workflow);
  if (w && (w.planId !== data.id || w.editingSessionId !== data.editingSessionId || w.testId !== data.testId || w.planRevision !== data.revision)) throw new ApiError(t('api.thePlanProgressDoesNotMatch'), 'INVALID_RESPONSE');
  const workflow = w && {
    phase: choice(w.phase, ['preparing','running','awaiting_input','awaiting_confirmation','reconciling','blocked','ready_to_publish','published'] as const),
    revision: revision(w.revision), contextRevision: revision(w.contextRevision), completedStages: revision(w.completedStages),
    lastProgressAt: string(w.lastProgressAt), attemptId: optionalString(w.attemptId),
    sequence: revision(w.sequence), actions: array(w.actions, string), reasonCode: optionalString(w.reasonCode), delayed: bool(w.delayed),
    runId: optionalString(w.runId), taskId: optionalString(w.taskId), stageId: optionalString(w.stageId),
    candidateVersionId: optionalString(w.candidateVersionId), bundleHash: w.bundleHash == null ? undefined : hash(w.bundleHash),
  };
  if (!stages.length || stages.length > 32 || new Set(stages.map((stage) => stage.id)).size !== stages.length) throw new ApiError(t('api.thePlansStageListHasAn'), 'INVALID_RESPONSE');
  return { workflow, id: string(data.id), testId: string(data.testId), editingSessionId: string(data.editingSessionId),
    revision: revision(data.revision), baseRevision: revision(data.baseRevision), contextRevision: revision(data.contextRevision),
    status: choice(data.status, ['draft', 'confirmed', 'running', 'composed', 'done', 'stopped'] as const), stages, throughStageId: optionalString(data.throughStageId),
    validationRunId: optionalString(data.validationRunId), error: optionalString(data.error), errorCode: optionalString(data.errorCode) };
}
function hash(value: unknown): string {
  const result = string(value);
  if (!/^[a-f0-9]{64}$/.test(result)) throw new ApiError(t('api.theBatchSummaryHashHasAn'), 'INVALID_RESPONSE');
  return result;
}
function parsePlanSummary(value: unknown): PlanSummary {
  const data = record(value);
  const candidates = array(data.candidates, (value) => {
    const item = record(value);
    return { testId: string(item.testId), versionId: string(item.versionId), name: string(item.name), slug: string(item.slug),
      moduleKind: choice(item.moduleKind, ['setup', 'step', 'page'] as const), revision: revision(item.revision), bundleHash: hash(item.bundleHash) };
  });
  if (candidates.length > 32) throw new ApiError(t('api.theBatchHasTooManyCandidates'), 'INVALID_RESPONSE');
  return { runId: string(data.runId), planId: string(data.planId), planRevision: revision(data.planRevision), batchHash: hash(data.batchHash),
    status: parseStatus(data.status), stale: bool(data.stale), publishReady: bool(data.publishReady),
    message: nullableString(data.message), description: nullableString(data.description), backgroundSummary: nullableString(data.backgroundSummary), name: nullableString(data.name),
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string), candidates };
}

function parseCatalogItem(value: unknown): CatalogItem {
  const data = record(value);
  const module = record(data.module);
  return {
    testId: string(data.testId), versionId: string(data.versionId), name: string(data.name), description: string(data.description),
    module: parseModule(module),
    validationRunId: nullableString(data.validationRunId), validationStatus: data.validationStatus === '' || data.validationStatus == null ? undefined : parseStatus(data.validationStatus),
    referencedBy: array(data.referencedBy, (value) => { const item = record(value); return { testId: string(item.testId), versionId: string(item.versionId) }; }),
  };
}

function parseDraft(value: unknown): Draft {
  const data = record(value);
  return {
    testId: string(data.testId), revision: revision(data.revision), script: string(data.script),
    module: data.module == null ? undefined : parseModule(data.module),
    updatedAt: string(data.updatedAt), validationRunId: optionalString(data.validationRunId),
    validationStatus: data.validationStatus == null ? undefined : parseStatus(data.validationStatus),
    reportUrl: optionalString(data.reportUrl),
    workspaceSettings: data.workspaceSettings == null ? undefined : parseWorkspaceSnapshot(data.workspaceSettings),
    editingSessionId: optionalString(data.editingSessionId),
    scriptOrigin: choice(data.scriptOrigin, ['ai', 'manual'] as const),
  };
}

function parseSimilarTest(value: unknown, testId: string): SimilarTestSuggestion {
  const data = record(value);
  const matchedTestId = string(data.testId);
  if (matchedTestId === testId) throw new ApiError(t('api.theSimilarTestIsTheSame'), 'INVALID_RESPONSE');
  return { id: string(data.id), testId: matchedTestId, name: string(data.name), content: string(data.content), createdAt: string(data.createdAt) };
}

function parseConversation(value: unknown): Conversation {
  const data = record(value);
  if (!Array.isArray(data.messages)) throw new ApiError(t('api.theConversationMessageHasAnInvalid'), 'INVALID_RESPONSE');
  const testId = string(data.testId);
  return {
    id: string(data.id), testId, messages: data.messages.map(parseMessage),
    activeRunId: optionalString(data.activeRunId),
    editingSessionId: optionalString(data.editingSessionId),
    similarTest: data.similarTest == null ? undefined : parseSimilarTest(data.similarTest, testId),
  };
}

function parseConversationPage(value: unknown, testId: string, editingSessionId: string, cursor?: ConversationCursor): ConversationPage {
  const data = record(value);
  const invalidPage = () => new ApiError(t('api.theConversationSessionOrPageInformation'), 'INVALID_RESPONSE');
  if (data.testId !== testId || data.editingSessionId !== editingSessionId) throw invalidPage();
  const nextCursor = nullableString(data.nextCursor);
  const messages = array(data.messages, (value): ConversationPageMessage => {
    const item = record(value);
    return {
      ...parseMessageMetadata(item),
      sequence: string(item.sequence),
      hasProposedScript: bool(item.hasProposedScript),
    };
  });
  const forward = cursor?.direction === 'after';
  let previous = forward ? BigInt(cursor.sequence) : 0n;
  const upperBound = cursor?.direction === 'before' ? BigInt(cursor.sequence) : 2n ** 63n;
  for (const message of messages) {
    if (!/^[1-9]\d{0,18}$/.test(message.sequence)) throw invalidPage();
    const sequence = BigInt(message.sequence);
    if (sequence <= previous || sequence >= upperBound) throw invalidPage();
    previous = sequence;
  }
  const cursorMessage = forward ? messages.at(-1) : messages[0];
  if (nextCursor !== null && nextCursor !== cursorMessage?.sequence) throw invalidPage();
  return {
    id: string(data.id), testId, editingSessionId, messages, nextCursor,
    activeRunId: optionalString(data.activeRunId),
    similarTest: data.similarTest == null ? undefined : parseSimilarTest(data.similarTest, testId),
  };
}

function parseActiveSession(value: unknown): ActiveEditingSession {
  const data = record(value);
  if (data.status !== 'active' && data.status !== 'discarding') throw new ApiError(t('api.theEditingSessionStatusDoesNot'), 'INVALID_RESPONSE');
  return { id: string(data.id), status: data.status, draftRevision: revision(data.draftRevision), updatedAt: string(data.updatedAt) };
}

function parseSummary(value: unknown): AcceptanceSummary {
  const data = record(value);
  if (typeof data.validForCurrentDraft !== 'boolean') throw new ApiError(t('api.theSummaryEligibilityHasAnInvalid'), 'INVALID_RESPONSE');
  return {
    runId: string(data.runId), status: parseStatus(data.status), revision: revision(data.revision), validationRunId: string(data.validationRunId),
    description: optionalString(data.description), backgroundSummary: optionalString(data.backgroundSummary), name: optionalString(data.name), validForCurrentDraft: data.validForCurrentDraft,
    suggestedTags: data.suggestedTags == null ? undefined : array(data.suggestedTags, string),
  };
}

function parseSession(value: unknown): EditingSession {
  const data = record(value);
  if (!['active', 'discarding', 'discarded', 'published'].includes(string(data.status)) || typeof data.reclaimPending !== 'boolean' || !Array.isArray(data.pendingRunIds)) throw new ApiError(t('api.theEditingSessionResponseHasAn'), 'INVALID_RESPONSE');
  const source = data.sourceVersion == null ? null : record(data.sourceVersion);
  return {
    id: string(data.id), testId: string(data.testId), workspaceId: string(data.workspaceId), status: data.status as EditingSession['status'],
    sourceVersionId: optionalString(data.sourceVersionId) ?? null,
    sourceVersion: source ? { id: string(source.id), description: optionalString(source.description) ?? null, backgroundSummary: optionalString(source.backgroundSummary) ?? null } : null,
    conversationId: string(data.conversationId), conversationSummary: optionalString(data.conversationSummary) ?? null,
    contextRevision: data.contextRevision == null ? undefined : revision(data.contextRevision),
    draft: data.draft == null ? null : parseDraft(data.draft), summary: data.summary == null ? null : parseSummary(data.summary),
    pendingRunIds: data.pendingRunIds.map(string), reclaimPending: data.reclaimPending,
    publishedVersionId: optionalString(data.publishedVersionId) ?? null, createdAt: string(data.createdAt), closedAt: optionalString(data.closedAt) ?? null,
    testDeleted: data.testDeleted === true,
  };
}

function parseCustomReportSettings(value: unknown): CustomReportSettings {
  const data = record(value);
  if (data.schemaVersion !== 1) throw new ApiError(t('api.theCustomReportSettingsVersionDoes'), 'INVALID_RESPONSE');
  const entries = array(data.items, (value) => {
    const item = record(value);
    return {
      id: string(item.id), stepId: string(item.stepId), title: string(item.title), description: optionalString(item.description),
      timing: choice(item.timing, ['before', 'after'] as const),
      capture: item.capture == null ? undefined : choice(item.capture, ['page', 'element'] as const),
      target: optionalString(item.target), highlight: optionalString(item.highlight),
    };
  });
  if (new Set(entries.map(({ id }) => id)).size !== entries.length) throw new ApiError(t('api.theCustomReportHasDuplicateEvidence'), 'INVALID_RESPONSE');
  return { schemaVersion: 1, items: entries };
}

function parseDraftCustomReport(value: unknown): DraftCustomReportState {
  const data = record(value);
  return {
    draftRevision: revision(data.draftRevision), stateRevision: revision(data.stateRevision),
    validationReady: bool(data.validationReady), behaviorConfirmed: bool(data.behaviorConfirmed),
    decision: choice(data.decision, ['undecided', 'configure', 'skip'] as const),
    candidate: data.candidate == null ? undefined : parseCustomReportSettings(data.candidate),
    latestPreviewId: optionalString(data.latestPreviewId),
    adoptedPreviewId: optionalString(data.adoptedPreviewId),
  };
}

function parseCustomReportPreview(value: unknown): CustomReportPreview {
  const data = record(value);
  return {
    id: string(data.id), draftRevision: revision(data.draftRevision), evidenceRunId: string(data.evidenceRunId),
    settings: parseCustomReportSettings(data.settings),
    status: choice(data.status, ['pending', 'ready', 'partial', 'unavailable'] as const),
    runStatus: parseStatus(data.runStatus), reportUrl: optionalString(data.reportUrl),
    indexUrl: optionalString(data.indexUrl), sourcePreviewId: optionalString(data.sourcePreviewId),
  };
}

export function createHttpApi(apiBase = '/api'): WhippetApi {
  const { base, request, setAdminToken } = createTransport(apiBase);
  const messages = createMessages(request);
  const { follow, recover, resultError, saved, watchMessage } = messages;
  const history = createHistoryApi(request);
  const id = encodeURIComponent;
  const draftReportPath = (testId: string, sessionId: string) => `/tests/${id(testId)}/editing-sessions/${id(sessionId)}/custom-report`;
  const workspaces = new Map<string, string>();
  const api: WhippetApi = {
    watchMessage,
    ...createAgentsApi(request),
    ...createWorkspaceApi(request, base, messages, history.getRun),
    ...history,
    setAdminToken,
    async logout(signal) { await request('/dev-logout', 'POST', signal, undefined, false, 204); },
    async login(userId, signal) {
      const data = record(await request('/dev-login', 'POST', signal, { userId }, false, 200));
      const user = parseUser(data.user);
      if (user.id !== userId) throw new ApiError(t('api.theIdentityReturnedByTheServer'), 'INVALID_RESPONSE');
      return user;
    },
    async getMe(signal) {
      return parseUser(record(await request('/me', 'GET', signal, undefined, false, 200)).user);
    },
    async listUsers(signal) {
      return items(await request('/users', 'GET', signal, undefined, false, 200), parseUser);
    },
    async updateUserRole(userId, role, signal) {
      const user = parseUser(record(await request(`/users/${id(userId)}/role`, 'PATCH', signal, { role }, false, 200)).user);
      if (user.id !== userId || user.role !== role) throw new ApiError(t('api.theResponseForSavingTheSite'), 'INVALID_RESPONSE');
      return user;
    },
    async interactiveApprovals(workspaceId, signal) {
      const data = record(await request(`/workspaces/${id(workspaceId)}/interactive-approvals`, 'GET', signal, undefined, 'ai', 200));
      return {
        runProfiles: array(data.runProfiles ?? [], string),
        items: array(data.items ?? [], value => {
          const item = record(value);
          return { ...parseApproval(item), profileId: string(item.profileId), tool: string(item.tool), testId: string(item.testId),
            versionId: optionalString(item.versionId), candidateId: optionalString(item.candidateId) };
        }),
      };
    },
    async approveRun(workspaceId, target, signal) {
      return parseApproval(await request(`/workspaces/${id(workspaceId)}/interactive-approvals`, 'POST', signal, target, 'ai', 200));
    },
    async interactiveReview(workspaceId, userId, target, signal) {
      const root = `/workspaces/${id(workspaceId)}/interactive-reviews`;
      const path = 'reviewId' in target ? `${root}/${id(target.reviewId)}` : `${root}?editingSessionId=${id(target.editingSessionId)}`;
      const decision = 'choice' in target && target.choice;
      const execution = 'execution' in target ? target.execution : undefined;
      const body = execution ?? (decision ? { choice: decision } : undefined);
      const data = record(await request(execution ? path + '/execution' : path, body ? 'POST' : 'GET', signal, body, 'ai', 200));
      if (data.workspaceId !== workspaceId || data.userId !== userId ||
          ('reviewId' in target ? data.reviewId !== target.reviewId : data.editingSessionId !== target.editingSessionId)) {
        throw new ApiError(t('api.theReviewDoesNotMatchYour'), 'INVALID_RESPONSE');
      }
      return {
        workspaceId, userId, reviewId: string(data.reviewId), profileId: string(data.profileId),
        status: string(data.status), name: string(data.name), description: string(data.description),
        externalActions: array(data.externalActions ?? [], string), externalStatus: optionalString(data.externalStatus),
        stageId: optionalString(data.stageId), candidateId: optionalString(data.candidateId),
        validationRunId: optionalString(data.validationRunId), expiresAt: optionalString(data.expiresAt),
        approvalId: optionalString(data.approvalId), approvalExpiresAt: optionalString(data.approvalExpiresAt),
        similarTestId: optionalString(data.similarTestId), similarName: optionalString(data.similarName),
        testId: optionalString(data.testId), editingSessionId: optionalString(data.editingSessionId), planId: optionalString(data.planId),
        revision: data.revision == null ? undefined : revision(data.revision),
        contextRevision: data.contextRevision == null ? undefined : revision(data.contextRevision),
        planRevision: data.planRevision == null ? undefined : revision(data.planRevision),
        sources: array(data.sources, value => {
          const source = record(value);
          return { role: string(source.role), sourceId: string(source.sourceId), kind: string(source.kind), name: string(source.name) };
        }),
        effects: array(data.effects, string), missing: array(data.missing, string),
      };
    },
    async getPlan(testId, editingSessionId, signal) {
      const data = record(await request(`/tests/${id(testId)}/plan?editingSessionId=${id(editingSessionId)}`, 'GET', signal, undefined, false, 200));
      if (data.plan === null) return null;
      const plan = parsePlan(data.plan);
      if (plan.testId !== testId || plan.editingSessionId !== editingSessionId) throw new ApiError(t('api.thePlanBelongsToADifferent'), 'INVALID_RESPONSE');
      return plan;
    },
    async savePlan(testId, input, signal) {
      const data = record(await request(`/tests/${id(testId)}/plan`, 'PUT', signal, { editingSessionId: input.editingSessionId, revision: input.revision, planRevision: input.planRevision, stages: input.stages.map(editableStage) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.testId !== testId || plan.editingSessionId !== input.editingSessionId) throw new ApiError(t('api.thePlanBelongsToADifferent'), 'INVALID_RESPONSE');
      return plan;
    },
    async getStageRetry(planId, stageId, signal) {
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/retry`, 'GET', signal));
      return parseStageRetry(data.retry);
    },
    async splitPlanStage(planId, stageId, input, signal) {
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/split`, 'POST', signal, { ...input, stages: input.stages.map(editableStage) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError(t('api.theSplitResponseBelongsToA'), 'INVALID_RESPONSE');
      return plan;
    },
    async continuePlanStage(planId, stageId, input, signal) {
      if (!Number.isSafeInteger(input.planRevision) || input.planRevision < 1 || !Number.isSafeInteger(input.moduleRevision) || input.moduleRevision < 1 || !input.sourceRunId || input.confirmed !== true) throw new ApiError(t('api.theStageContinuationCasHasAn'), 'INVALID_REQUEST');
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/continue`, 'POST', signal, input, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError(t('api.theContinuationResponseBelongsToA'), 'INVALID_RESPONSE');
      return plan;
    },
    async retryStage(planId, stageId, input, signal) {
      if (!validRepairContent(input.content) || input.confirmed !== true || !Number.isSafeInteger(input.planRevision) || input.planRevision < 1 || !Number.isSafeInteger(input.moduleRevision) || input.moduleRevision < 1 || !Number.isSafeInteger(input.moduleContextRevision) || input.moduleContextRevision < 0) throw new ApiError(t('api.theRepairInstructionsOrRetryCas'), 'INVALID_REQUEST');
      const { planRevision, moduleRevision, moduleContextRevision, confirmed, content } = input;
      const data = record(await request(`/plans/${id(planId)}/stages/${id(stageId)}/retry`, 'POST', signal, { planRevision, moduleRevision, moduleContextRevision, confirmed, content }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError(t('api.thePlanRetryResponseDoesNot'), 'INVALID_RESPONSE');
      return plan;
    },
    async confirmPlan(planId, planRevision, signal, throughStageId) {
      const data = record(await request(`/plans/${id(planId)}/confirm`, 'POST', signal, { planRevision, confirmed: true, ...(throughStageId ? { throughStageId } : {}) }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError(t('api.thePlanResponseDoesNotMatch'), 'INVALID_RESPONSE');
      return plan;
    },
    async cancelPlan(planId, planRevision, signal) {
      const data = record(await request(`/plans/${id(planId)}/cancel`, 'POST', signal, { planRevision }, false, 200));
      const plan = parsePlan(data.plan);
      if (plan.id !== planId) throw new ApiError(t('api.thePlanResponseDoesNotMatch'), 'INVALID_RESPONSE');
      return plan;
    },
    async getPlanSummary(planId, signal) {
      const data = record(await request(`/plans/${id(planId)}/summary`, 'GET', signal, undefined, false, 200));
      if (data.summary === null) return null;
      const summary = parsePlanSummary(data.summary);
      if (summary.planId !== planId) throw new ApiError(t('api.theBatchSummaryBelongsToA'), 'INVALID_RESPONSE');
      return summary;
    },
    async requestPlanSummary(planId, planRevision, validationRunId, signal) {
      const data = record(await request(`/plans/${id(planId)}/summary`, 'POST', signal, { planRevision, validationRunId }, false, [200, 202]));
      return parseRun(data.run);
    },
    async publishPlan(planId, planRevision, summaryRunId, signal) {
      const data = record(await request(`/plans/${id(planId)}/publish`, 'POST', signal, { planRevision, confirmed: true, summaryRunId }, false, 200));
      return { usecaseVersion: parseVersion(data.usecaseVersion), moduleVersions: array(data.moduleVersions, (value) => parseVersion(value)) };
    },
    async listCatalog(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/catalog`, 'GET', signal), parseCatalogItem);
    },
    async continueAuthor(runId, editingSessionId, revision, signal) {
      const data = record(await request(`/runs/${id(runId)}/continue`, 'POST', signal, { editingSessionId, revision }, false, 202));
      return { run: parseRun(data.run), conversationId: string(data.conversationId) };
    },
    async listTests(workspaceId, signal) {
      return items(await request(`/workspaces/${id(workspaceId)}/tests`, 'GET', signal), parseTest);
    },
    async listArchivedTests(workspaceId, signal) {
      const tests = items(await request(`/workspaces/${id(workspaceId)}/archived-tests`, 'GET', signal, undefined, false, 200), parseTest);
      if (tests.some((test) => test.workspaceId !== workspaceId || !test.archived)) throw new ApiError(t('api.theArchivedTestListBelongsTo'), 'INVALID_RESPONSE');
      return tests;
    },
    async archiveTest(testId, signal) {
      await request(`/tests/${id(testId)}/archive`, 'POST', signal, { confirmed: true }, false, 204);
    },
    async getTest(testId, signal) {
      const test = parseTest(await request(`/tests/${id(testId)}`, 'GET', signal));
      workspaces.set(test.id, test.workspaceId);
      return test;
    },
    async updateTestMetadata(testId, patch, signal) {
      const test = parseTest(await request(`/tests/${id(testId)}/metadata`, 'PATCH', signal, patch));
      if (test.id !== testId || test.metadataRevision !== patch.metadataRevision + 1) throw new ApiError(t('api.theResponseForSavingTheTest'), 'INVALID_RESPONSE');
      return test;
    },
    async createRun(testId, signal, options) {
      return parseRun(await request(`/tests/${id(testId)}/runs`, 'POST', signal, options));
    },
    async createTest(workspaceId, input, signal) {
      return parseTest(await request(`/workspaces/${id(workspaceId)}/tests`, 'POST', signal, input));
    },
    async getDraft(testId, editingSessionId, signal) {
      const draft = parseDraft(await request(`/tests/${id(testId)}/draft`, 'GET', signal));
      if (draft.editingSessionId !== editingSessionId) throw new ApiError(t('api.theDraftNowBelongsToAnother'), 'SESSION_CONFLICT', 409);
      return draft;
    },
    async saveDraft(testId, editingSessionId, revision, script, signal, module) {
      const saved = parseDraft(await request(`/tests/${id(testId)}/draft`, 'PUT', signal, { editingSessionId, revision, script, ...(module ? { module } : {}) }));
      if (module && !saved.module) throw new ApiError(t('api.theModuleSaveResponseIsMissing'), 'INVALID_RESPONSE');
      return saved;
    },
    async validateDraft(testId, editingSessionId, revision, signal) {
      return parseRun(await request(`/tests/${id(testId)}/draft/validate`, 'POST', signal, { editingSessionId, revision }));
    },
    async publishTest(testId, editingSessionId, revision, summaryRunId, signal) {
      return parseVersion(await request(`/tests/${id(testId)}/publish`, 'POST', signal, { editingSessionId, revision, summaryRunId, confirmed: true }));
    },
    async cancelRun(runId, signal) {
      return parseRun(await request(`/runs/${id(runId)}/cancel`, 'POST', signal));
    },
    async getConversation(testId, editingSessionId, signal) {
      const conversation = parseConversation(await request(`/tests/${id(testId)}/conversation?editingSessionId=${id(editingSessionId)}`, 'GET', signal));
      if (conversation.editingSessionId !== editingSessionId) throw new ApiError(t('api.theConversationSessionDoesNotMatch'), 'SESSION_CONFLICT', 409);
      return conversation;
    },
    async getConversationPage(testId, editingSessionId, cursor, signal) {
      const query = new URLSearchParams({ editingSessionId, view: 'page' });
      if (cursor) query.set(cursor.direction, cursor.sequence);
      const raw = record(await request(`/tests/${id(testId)}/conversation?${query}`, 'GET', signal));
      const page = parseConversationPage(raw, testId, editingSessionId, cursor);
      if (!signal?.aborted && cursor?.direction !== 'before' && (raw.messageRequest || saved(editingSessionId))) {
        const workspace = workspaces.get(testId) ?? (await api.getTest(testId, signal)).workspaceId;
        recover(editingSessionId, workspace, raw.messageRequest);
      }
      return page;
    },
    async getConversationScript(testId, editingSessionId, conversationId, messageId, signal) {
      const query = new URLSearchParams({ editingSessionId, view: 'script', messageId });
      const data = record(await request(`/tests/${id(testId)}/conversation?${query}`, 'GET', signal));
      if (data.testId !== testId || data.editingSessionId !== editingSessionId || data.conversationId !== conversationId || data.messageId !== messageId) {
        throw new ApiError(t('api.theScriptChangesBelongToA'), 'INVALID_RESPONSE');
      }
      return { baseScript: optionalString(data.baseScript), resultScript: optionalString(data.resultScript) };
    },
    async sendMessage(testId, editingSessionId, content, revision, signal) {
      const workspace = workspaces.get(testId) ?? (await api.getTest(testId, signal)).workspaceId;
      const data = await follow(editingSessionId, workspace, crypto.randomUUID(), signal, {
        path: `/tests/${id(testId)}/messages`, body: { editingSessionId, content, revision },
      });
      if (data.state === 'similar') return { conversationId: string(data.conversationId), similarTest: parseSimilarTest(data.similarTest, testId) };
      if (data.state !== 'dispatched') throw resultError(data);
      const run = await api.getRun(string(data.runId), signal, workspace);
      if (run.id !== data.runId || run.workspaceId !== workspace || run.testId !== testId || run.editingSessionId !== editingSessionId) throw new ApiError(t('api.theTestTaskBelongsToA'), 'SESSION_CONFLICT');
      return { conversationId: string(data.conversationId), run };
    },
    draftCustomReport: {
      async getState(testId, sessionId, signal) {
        return parseDraftCustomReport(await request(draftReportPath(testId, sessionId), 'GET', signal, undefined, false, 200));
      },
      async decide(testId, sessionId, input, signal) {
        const state = parseDraftCustomReport(await request(`${draftReportPath(testId, sessionId)}/decision`, 'POST', signal, input, false, 200));
        if (state.draftRevision !== input.revision) throw new ApiError(t('api.theCustomReportSettingsDoNot'), 'INVALID_RESPONSE');
        return state;
      },
      async createPreview(testId, sessionId, input, signal) {
        const preview = parseCustomReportPreview(await request(`${draftReportPath(testId, sessionId)}/previews`, 'POST', signal, input, false, 202));
        if (preview.draftRevision !== input.revision) throw new ApiError(t('api.theCustomReportPreviewDoesNot'), 'INVALID_RESPONSE');
        return preview;
      },
      async getPreview(testId, sessionId, previewId, signal) {
        const preview = parseCustomReportPreview(await request(`${draftReportPath(testId, sessionId)}/previews/${id(previewId)}`, 'GET', signal, undefined, false, 200));
        if (preview.id !== previewId) throw new ApiError(t('api.theCustomReportPreviewDoesNot2'), 'INVALID_RESPONSE');
        return preview;
      },
      async adopt(testId, sessionId, input, signal) {
        const state = parseDraftCustomReport(await request(`${draftReportPath(testId, sessionId)}/adopt`, 'POST', signal, input, false, 200));
        if (state.draftRevision !== input.revision || state.adoptedPreviewId !== input.previewId) {
          throw new ApiError(t('api.theResultDoesNotMatchThe'), 'INVALID_RESPONSE');
        }
        return state;
      },
    },
    async decideSimilarTest(testId, editingSessionId, reviewId, revision, selection, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-sessions/${id(editingSessionId)}/similar-test`, 'POST', signal,
        { id: reviewId, revision, choice: selection }, false, selection === 'continue' ? 202 : 200));
      if (selection === 'continue') {
        const run = parseRun(data.run);
        if (run.testId !== testId || run.editingSessionId !== editingSessionId || run.draftRevision !== revision || run.kind !== 'author') {
          throw new ApiError(t('api.theNewTestTaskDoesNot'), 'INVALID_RESPONSE');
        }
        return { run };
      }
      const test = parseTest(data.test);
      if (test.id === testId || !test.publishedVersionId || test.activeEditingSession?.status !== 'active') {
        throw new ApiError(t('api.theSimilarTestsEditingSessionDoes'), 'INVALID_RESPONSE');
      }
      return { test };
    },
    async startEditingSession(testId, signal) {
      return parseSession(record(await request(`/tests/${id(testId)}/editing-session`, 'POST', signal, {})).session);
    },
    async getActiveEditingSession(testId, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-session`, 'GET', signal));
      return data.session === null ? null : parseSession(data.session);
    },
    editingEvent(testId, sessionId, after, signal) {
      return progressEvent(request, `/tests/${id(testId)}/editing-sessions/${id(sessionId)}`, 'workflow', sessionId, after, signal);
    },
    async getEditingSession(testId, sessionId, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}`, 'GET', signal));
      const session = parseSession(data.session);
      if (data.workflow != null) {
        const w = record(data.workflow);
        if (w.testId !== testId || w.editingSessionId !== sessionId || !Number.isSafeInteger(w.sequence)) throw new ApiError(t('api.theEditingProgressDoesNotMatch'), 'INVALID_RESPONSE');
        session.workflowSequence = revision(w.sequence);
      }
      return session;
    },
    async discardEditingSession(testId, sessionId, revision, signal) {
      await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}/discard`, 'POST', signal, { revision, confirmed: true });
      // 以純讀端點確認真實狀態，不從 POST 成功碼推定已完成回收。
      return parseSession(record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}`, 'GET', signal)).session);
    },
    async replaceDraftWithNewTest(testId, sessionId, revision, replyId, signal) {
      const data = record(await request(`/tests/${id(testId)}/editing-sessions/${id(sessionId)}/replace-with-new-test`, 'POST', signal, { revision, replyId, confirmed: true }));
      const sourceTest = parseTest(data.sourceTest);
      const test = parseTest(data.test);
      if (sourceTest.id !== testId || test.id === testId || test.workspaceId !== sourceTest.workspaceId) {
        throw new ApiError(t('api.theResponseForDiscardingTheDraft'), 'INVALID_RESPONSE');
      }
      return { sourceTest, test };
    },
    async requestSummary(testId, editingSessionId, revision, validationRunId, signal) {
      return parseRun(record(await request(`/tests/${id(testId)}/draft/summary`, 'POST', signal, { editingSessionId, revision, validationRunId })).run);
    },
  };
  return api;
}

export function resolveReportUrl(reportUrl: string | undefined, apiBase: string, pageUrl: string): string | null {
  if (!reportUrl) return null;
  try {
    const base = new URL(`${apiBase.replace(/\/+$/, '')}/`, pageUrl);
    const url = new URL(reportUrl, base);
    // Server-generated artifact links are rooted at the internal API.
    if (reportUrl.startsWith('/api/runs/') && url.pathname.startsWith('/api/runs/')) {
      url.pathname = base.pathname + url.pathname.slice('/api/'.length);
    }
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

export function resolveCustomReportPreviewUrl(preview: CustomReportPreview, apiBase: string, pageUrl: string): string | null {
  const href = resolveReportUrl(preview.reportUrl, apiBase, pageUrl);
  if (!href) return null;
  const directory = `runs/${encodeURIComponent(preview.evidenceRunId)}/artifacts`;
  const original = resolveReportUrl(`${directory}/custom-report.html`, apiBase, pageUrl);
  const rendered = resolveReportUrl(`${directory}/custom-report-preview-${encodeURIComponent(preview.id)}.html`, apiBase, pageUrl);
  return href === rendered || (!preview.sourcePreviewId && href === original) ? href : null;
}
