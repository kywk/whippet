import { t } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, errorMessage } from './api';
import { formatDate, Notice } from './components';
import type { AgentToken, AgentToolAudit, WhippetApi } from './types';

type Availability = 'loading' | 'ready' | 'disabled' | 'unavailable';

const decisionLabel: Record<AgentToolAudit['decision'], string> = {
  get allowed() { return t('agents.allowed'); }, get denied() { return t('agents.denied'); }, get rate_limited() { return t('agents.rateLimited'); }, get failed() { return t('common.failed2'); },
};

function accessError(error: unknown): string {
  if (error instanceof ApiError && error.status === 401) return t('agents.theAdminSessionHasExpiredSign');
  return errorMessage(error);
}

export function WorkspaceAgentAccess({ api, workspaceId, active }: { api: WhippetApi; workspaceId: string; active: boolean }) {
  const [availability, setAvailability] = useState<Availability>('loading');
  const [tokens, setTokens] = useState<AgentToken[]>([]);
  const [audit, setAudit] = useState<AgentToolAudit[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [plainToken, setPlainToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [auditBusy, setAuditBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [auditError, setAuditError] = useState<string>();
  const request = useRef<AbortController | null>(null);
  const generation = useRef(0);
  const createRequest = useRef<AbortController | null>(null);
  const createGeneration = useRef(0);
  const createLock = useRef(false);
  const activeRef = useRef(active);
  activeRef.current = active;

  const reload = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController(); request.current = controller;
    const turn = ++generation.current;
    setAvailability('loading'); setError(undefined); setAuditError(undefined);
    try {
      const [nextTokens, nextAudit] = await Promise.all([
        api.listAgentTokens(workspaceId, controller.signal),
        api.listAgentToolAudit(workspaceId, undefined, controller.signal),
      ]);
      if (controller.signal.aborted || turn !== generation.current) return;
      setTokens(nextTokens); setAudit(nextAudit.items); setCursor(nextAudit.nextCursor); setAvailability('ready');
    } catch (cause) {
      if (controller.signal.aborted || turn !== generation.current) return;
      setAvailability(cause instanceof ApiError && cause.status === 503 && cause.code === 'disabled' ? 'disabled' : 'unavailable');
      if (!(cause instanceof ApiError && cause.status === 503 && cause.code === 'disabled')) setError(accessError(cause));
    }
  }, [api, workspaceId]);

  useEffect(() => {
    if (active) { setBusy(false); void reload(); }
    else { request.current?.abort(); ++generation.current; setBusy(false); setPlainToken(''); setName(''); }
    return () => {
      request.current?.abort(); ++generation.current;
      ++createGeneration.current;
      createRequest.current?.abort();
      createRequest.current = null;
      createLock.current = false;
    };
  }, [active, reload]);

  async function create(event: FormEvent) {
    event.preventDefault();
    if (createLock.current || !activeRef.current) return;
    const trimmed = name.trim();
    if (!trimmed || Array.from(trimmed).length > 100) { setError(t('agents.theNameMustBe1To')); return; }
    const controller = new AbortController();
    const turn = ++createGeneration.current;
    createRequest.current = controller;
    createLock.current = true;
    setBusy(true); setError(undefined); setPlainToken('');
    try {
      const created = await api.createAgentToken(workspaceId, trimmed, controller.signal);
      if (controller.signal.aborted || turn !== createGeneration.current || !activeRef.current) return;
      setPlainToken(created.token);
      setTokens((previous) => [created.agentToken, ...previous.filter((item) => item.id !== created.agentToken.id)]);
      setName('');
    } catch (cause) {
      if (!controller.signal.aborted && turn === createGeneration.current && activeRef.current) setError(t('agents.ifYouAreNotSureOf', { accessError: accessError(cause) }));
    } finally {
      if (turn === createGeneration.current) {
        createRequest.current = null;
        createLock.current = false;
        setBusy(false);
      }
    }
  }

  async function revoke(tokenId: string) {
    if (busy || !window.confirm(t('agents.thisAgentTokenStopsWorkingAs'))) return;
    setBusy(true); setError(undefined); setPlainToken('');
    try {
      await api.revokeAgentToken(workspaceId, tokenId);
      if (!activeRef.current) return;
      // 以 Server 清單確認撤銷狀態，不在前端猜測 revokedAt。
      const next = await api.listAgentTokens(workspaceId);
      setTokens(next);
    } catch (cause) { if (activeRef.current) setError(t('agents.reloadTheListToCheckWhether', { accessError: accessError(cause) })); }
    finally { setBusy(false); }
  }

  async function moreAudit() {
    if (!cursor || auditBusy) return;
    setAuditBusy(true); setAuditError(undefined);
    try {
      const next = await api.listAgentToolAudit(workspaceId, cursor);
      if (!activeRef.current) return;
      setAudit((previous) => [...previous, ...next.items.filter((item) => !previous.some((prior) => prior.id === item.id))]);
      setCursor(next.nextCursor);
    } catch (cause) { if (activeRef.current) setAuditError(accessError(cause)); }
    finally { setAuditBusy(false); }
  }

  return <section className="workspace-agent-access" aria-labelledby="agent-access-title">
    <h3 id="agent-access-title">{t('agents.externalAgentAccess')}</h3>
    <p className="inline-hint">{t('agents.theAdminKeySignsYouIn')}</p>
    {availability === 'loading' ? <p role="status">{t('agents.loadingAgentTokensAndTheTool')}</p> : null}
    {availability === 'disabled' ? <p className="settings-impact">{t('agents.theAdminGateIsNotSet')}</p> : null}
    {availability === 'unavailable' ? <>{error ? <Notice message={error} /> : <p className="inline-hint">{t('agents.thisAreaIsUnavailableRightNow')}</p>}<button className="button secondary compact" onClick={() => { void reload(); }}>{t('common.reload')}</button></> : null}
    {availability === 'ready' ? <>
      <form className="agent-token-form" onSubmit={(event) => { void create(event); }}>
        <label className="settings-field">{t('agents.tokenName')}
          <input className="text-input" value={name} onChange={(event) => setName(event.target.value)} autoComplete="off" maxLength={200} disabled={busy} required />
        </label>
        <button className="button primary compact" type="submit" disabled={busy || !name.trim()}>{busy ? t('common.working') : t('agents.createAgentToken')}</button>
      </form>
      {plainToken ? <div className="agent-token-once" role="status">
        <strong>{t('agents.saveTheTokenNowYouCannot')}</strong>
        <label className="settings-field">{t('agents.newAgentTokenShownOnlyOnce')}<input className="text-input mono" type="text" value={plainToken} readOnly spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} /></label>
        <button className="button secondary compact" type="button" onClick={() => setPlainToken('')}>{t('agents.clearToken')}</button>
      </div> : null}
      {error ? <Notice message={error} /> : null}
      <div className="agent-access-heading"><h4>Agent Token</h4><button className="button quiet compact" disabled={busy} onClick={() => { setPlainToken(''); void reload(); }}>{t('common.reload')}</button></div>
      {tokens.length ? <ul className="agent-token-list">{tokens.map((token) => <li key={token.id}>
        <div><strong>{token.name}</strong><p className="settings-meta">{t('agents.createdLastUsed', { date: formatDate(token.createdAt), value: token.lastUsedAt ? formatDate(token.lastUsedAt) : t('agents.neverUsed') })}</p><p className="settings-meta">{token.revokedAt ? t('agents.revoked2', { date: formatDate(token.revokedAt) }) : t('agents.active')}</p></div>
        {!token.revokedAt ? <button className="button secondary compact" disabled={busy} onClick={() => { void revoke(token.id); }}>{t('agents.revoke')}</button> : null}
      </li>)}</ul> : <p className="inline-hint">{t('agents.noAgentTokensYet')}</p>}
      <h4>{t('agents.toolAuditLog')}</h4>
      {audit.length ? <ul className="agent-audit-list">{audit.map((item) => <li key={item.id}><strong>{item.toolName}</strong><span>{decisionLabel[item.decision]}</span><time dateTime={item.occurredAt}>{formatDate(item.occurredAt)}</time><small>{t('agents.tokenId', { tokenId: item.tokenId })}</small></li>)}</ul> : <p className="inline-hint">{t('agents.noToolCallsYet')}</p>}
      {auditError ? <Notice message={auditError} /> : null}
      {cursor ? <button className="button secondary compact" disabled={auditBusy} onClick={() => { void moreAudit(); }}>{auditBusy ? t('agents.loading') : t('agents.loadMoreAuditEntries')}</button> : null}
    </> : null}
  </section>;
}
