import { t } from '../i18n';
import type { ServerNotice } from '../notices';
import { RUN_STATUSES } from '../types';
import type { VersionConversationMessage, AuthorEngine, Message, RunStatus, WorkspaceSettingsSnapshot } from '../types';
import { ApiError } from './errors';

export function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    throw new ApiError(t('api.theApiResponseHasAnUnexpected'), 'INVALID_RESPONSE');
  }
  return value as Record<string, unknown>;
}

export function string(value: unknown): string {
  if (typeof value !== 'string') throw new ApiError(t('api.theApiResponseIsMissingA'), 'INVALID_RESPONSE');
  return value;
}

export function optionalString(value: unknown): string | undefined {
  return value == null ? undefined : string(value);
}

export function revision(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) {
    throw new ApiError(t('api.theApiRevisionHasAnInvalid'), 'INVALID_RESPONSE');
  }
  return value;
}

export function parseStatus(value: unknown): RunStatus {
  const status = string(value);
  if (!RUN_STATUSES.some((item) => item === status)) {
    throw new ApiError(t('api.unrecognizedRunStatus', { status }), 'INVALID_RESPONSE');
  }
  return status as RunStatus;
}

export function parseAuthorEngine(value: unknown): AuthorEngine {
  return choice(value, ['builtin', 'external'] as const);
}

export function parseWorkspaceSnapshot(value: unknown): WorkspaceSettingsSnapshot {
  const data = record(value);
  const settingsRevision = revision(data.revision);
  if (settingsRevision < 1 || !Array.isArray(data.sites) || typeof data.timeoutMs !== 'number' || !Number.isSafeInteger(data.timeoutMs) || data.timeoutMs < 1 || data.timeoutMs > 3_600_000) {
    throw new ApiError(t('api.theWorkspaceSettingsHaveAnInvalid'), 'INVALID_RESPONSE');
  }
  return {
    revision: settingsRevision,
    sites: data.sites.map((value: unknown) => { const site = record(value); return { name: string(site.name), url: string(site.url) }; }),
    defaultTestUrl: string(data.defaultTestUrl), timeoutMs: data.timeoutMs,
  };
}

export function bool(value: unknown): boolean {
  if (typeof value !== 'boolean') throw new ApiError(t('api.anApiTrueFalseFieldHas'), 'INVALID_RESPONSE');
  return value;
}

export function nullableString(value: unknown): string | null { return value === null ? null : string(value); }
export function array<T>(value: unknown, parse: (item: unknown) => T): T[] {
  if (!Array.isArray(value)) throw new ApiError(t('api.anApiListFieldHasAn'), 'INVALID_RESPONSE');
  return value.map(parse);
}
export function choice<T extends string>(value: unknown, choices: readonly T[]): T {
  if (typeof value !== 'string' || !choices.includes(value as T)) throw new ApiError(t('api.anApiStatusFieldHasAn'), 'INVALID_RESPONSE');
  return value as T;
}

export function optionalNumber(value: unknown): number | undefined {
  if (value == null) return undefined;
  if (typeof value !== 'number' || !Number.isFinite(value)) throw new ApiError(t('api.anApiNumberFieldHasAn'), 'INVALID_RESPONSE');
  return value;
}
export function positiveRevision(value: unknown): number {
  const result = revision(value);
  if (result < 1) throw new ApiError(t('api.theAiManagementVersionHasAn'), 'INVALID_RESPONSE');
  return result;
}

export function parseNotices(value: unknown): ServerNotice[] | undefined {
  if (value == null) return undefined;
  return array(value, (item) => {
    const data = record(item);
    return { code: string(data.code), message: string(data.message), params: data.params == null ? undefined : record(data.params) as ServerNotice['params'] };
  });
}

export function parseMessageText(data: Record<string, unknown>): VersionConversationMessage {
  if (data.role !== 'user' && data.role !== 'assistant') throw new ApiError(t('api.theConversationRoleHasAnInvalid'), 'INVALID_RESPONSE');
  return { id: string(data.id), role: data.role, content: string(data.content), notices: parseNotices(data.notices), createdAt: string(data.createdAt) };
}

export function parseMessageMetadata(data: Record<string, unknown>): Omit<Message, 'baseScript' | 'proposedScript'> {
  return {
    ...parseMessageText(data),
    runId: optionalString(data.runId), baseRevision: data.baseRevision == null ? undefined : revision(data.baseRevision),
    appliedRevision: data.appliedRevision == null ? undefined : revision(data.appliedRevision),
    validationRunId: optionalString(data.validationRunId),
    newTestNeeded: data.newTestNeeded === true,
  };
}

export function parseMessage(value: unknown): Message {
  const data = record(value);
  return { ...parseMessageMetadata(data), baseScript: optionalString(data.baseScript), proposedScript: optionalString(data.proposedScript) };
}

export function items<T>(value: unknown, parse: (item: unknown) => T): T[] {
  const data = record(value);
  if (!Array.isArray(data.items)) throw new ApiError(t('api.theApiListHasAnInvalid'), 'INVALID_RESPONSE');
  return data.items.map(parse);
}
