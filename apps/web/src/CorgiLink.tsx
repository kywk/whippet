import { t } from './i18n';
import { useLayoutEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import type { AgentAdminApi, CorgiLink, CorgiLinkStatus } from './agentTypes';
import { Notice, formatDate } from './components';

export const CORGI_STATUS_TEXT: Record<CorgiLinkStatus, string> = {
  get creating() { return t('agents.creating'); }, get pending_setup() { return t('agents.waitingToBeSetUp'); }, get partial() { return t('agents.partlyAvailable'); }, get available() { return t('common.available'); },
  get unavailable() { return t('agents.unavailable'); }, get paused() { return t('agents.paused'); }, get archived() { return t('common.archived'); }, get no_access() { return t('agents.noAccess'); },
};
const REASON_TEXT: Record<string, string> = {
  get rate_limited() { return t('agents.corgiAskedToTryAgainLater'); },
  get unknown_result() { return t('agents.theLastCreationResultIsUnknown'); },
  get create_forbidden() { return t('agents.theParentProjectCannotCreateSubprojects'); },
  get parent_not_visible() { return t('agents.theParentProjectIsNotVisible'); },
  get create_conflict() { return t('agents.theSubprojectsExternalCodeConflictsOr'); },
  get not_configured() { return t('agents.theCorgiConnectionIsNotFully'); },
  get no_access() { return t('agents.theSubprojectIsNotVisibleTo'); },
  get discovery_failed() { return t('agents.couldNotReadTheSubprojectsA2a'); },
  get alias_not_published() { return t('agents.notPublishedOrTheCurrentKey'); },
  get alias_paused() { return t('agents.theAliasIsPausedCheckAgain'); },
  get alias_status_unknown() { return t('agents.couldNotConfirmTheAliasStatus'); },
  get invalid_status() { return t('agents.corgiReturnedAnUnknownStatus'); },
};
const STATUS_HINT: Partial<Record<CorgiLinkStatus, string>> = {
  get creating() { return t('agents.creationRequestRegisteredWhippetCreatesA'); },
  get pending_setup() { return t('agents.subprojectCreatedWaitingForACorgi'); },
  get partial() { return t('agents.workCanOnlyBeSentTo'); },
  get unavailable() { return t('agents.thisSubprojectIsNotAcceptingNew'); },
  get paused() { return t('agents.theSubprojectIsPausedSoNew'); },
  get archived() { return t('agents.theSubprojectIsArchivedInCorgi'); },
};

interface Props { api: AgentAdminApi; workspaceId: string; canManage: boolean; active: boolean; refreshKey: number }

function useCorgiLink({ api, workspaceId, active, refreshKey }: Props) {
  const [link, setLink] = useState<CorgiLink | null>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [denied, setDenied] = useState(false);
  const pending = useRef(new Set<string>());
  const session = useRef<{
    workspaceId: string;
    read: () => void;
    write: (send: () => Promise<CorgiLink>) => void;
  } | null>(null);

  useLayoutEffect(() => {
    setLink(undefined);
    setError(undefined);
    setDenied(false);
    if (!active) return;

    // 每次啟用都有自己的閉包。切回同區也不會沿用舊世代。
    let generation = 0;
    let timer: number | undefined;
    let controller: AbortController | undefined;
    let creating = false;

    function invalidate() {
      generation++;
      window.clearTimeout(timer);
      controller?.abort();
      controller = undefined;
    }

    function fail(cause: unknown) {
      setError(errorMessage(cause));
      const forbidden = cause instanceof ApiError && (cause.status === 401 || cause.status === 403);
      if (forbidden) {
        creating = false;
        setLink(undefined);
        setDenied(true);
      }
      return forbidden;
    }

    async function read() {
      if (document.visibilityState !== 'visible' || pending.current.has(workspaceId) || controller) return;
      window.clearTimeout(timer);
      const current = generation;
      controller = new AbortController();
      try {
        const result = await api.getCorgiLink(workspaceId, controller.signal);
        if (current !== generation) return;
        creating = result?.status === 'creating';
        setLink(result);
        setError(undefined);
        setDenied(false);
      } catch (cause) {
        if (current === generation) fail(cause);
      } finally {
        if (current === generation) {
          controller = undefined;
          if (creating) timer = window.setTimeout(read, 5000);
        }
      }
    }

    async function write(send: () => Promise<CorgiLink>) {
      if (pending.current.has(workspaceId)) return;
      invalidate();
      const current = generation;
      pending.current.add(workspaceId);
      setBusy(true);
      let forbidden = false;
      try {
        const result = await send();
        if (current !== generation) return;
        creating = result.status === 'creating';
        setLink(result);
        setError(undefined);
      } catch (cause) {
        if (current === generation) forbidden = fail(cause);
      } finally {
        pending.current.delete(workspaceId);
        // 寫入無法撤回。若已切回原區，只喚醒新世代讀取，不套用舊結果。
        if (session.current?.workspaceId === workspaceId) {
          setBusy(false);
          if (!forbidden) session.current.read();
        }
      }
    }

    function visibilityChanged() {
      invalidate();
      void read();
    }

    setBusy(pending.current.has(workspaceId));
    session.current = { workspaceId, read, write };
    document.addEventListener('visibilitychange', visibilityChanged);
    void read();
    return () => {
      session.current = null;
      document.removeEventListener('visibilitychange', visibilityChanged);
      invalidate();
    };
  }, [active, api, workspaceId, refreshKey]);

  return { link, error, busy, denied, session };
}

export function WorkspaceCorgiLink(props: Props) {
  const { api, workspaceId, canManage } = props;
  const { link, error, busy, denied, session } = useCorgiLink(props);

  function archive(projectId: string) {
    const reason = window.prompt(t('agents.thisPermanentlyArchivesCorgiSubprojectIt', { projectId }))?.trim();
    if (!reason) return;
    session.current?.write(() => api.archiveCorgiLink(workspaceId, projectId, reason));
  }

  function reconcile() {
    session.current?.write(() => api.reconcileCorgiLink(workspaceId));
  }

  if (!link && !error) return null;
  return <section className="agent-section" aria-label={t('agents.corgiSubproject')}>
    <h3>{t('agents.corgiSubproject')}</h3>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {error && !link && !denied ? <button type="button" className="button secondary" onClick={() => session.current?.read()}>{t('common.retry')}</button> : null}
    {link ? <>
      <dl className="layers">
        <div><dt>{t('agents.status')}</dt><dd className={link.status === 'no_access' || link.status === 'unavailable' ? 'agent-status-bad' : undefined}>{CORGI_STATUS_TEXT[link.status]}</dd></div>
        <div><dt>{t('agents.externalCode')}</dt><dd>{link.externalProjectId}</dd></div>
        <div><dt>{t('agents.subprojectId')}</dt><dd>{link.projectId ?? t('agents.notCreatedYet')}</dd></div>
        <div><dt>{t('agents.availableA2aAliases')}</dt><dd>{link.total ? `${link.available} / ${link.total}` : t('agents.noDataYet')}</dd></div>
        <div><dt>{t('agents.lastChecked')}</dt><dd>{link.lastCheckedAt ? formatDate(link.lastCheckedAt) : t('agents.notCheckedYet')}</dd></div>
      </dl>
      {STATUS_HINT[link.status] ? <p className="hint">{STATUS_HINT[link.status]}</p> : null}
      {link.reason ? <p className="blocked-hint" role="status">{REASON_TEXT[link.reason] ?? link.reason}{link.traceId ? t('agents.traceId2', { traceId: link.traceId }) : ''}{link.retryAt ? t('agents.nextAttempt', { date: formatDate(link.retryAt) }) : ''}</p> : null}
      {link.aliases.length ? <ul className="agent-probe" aria-label={t('agents.a2aAliasStatus')}>
        {link.aliases.map((r) => <li key={r.name}>{t('agents.nameValueFormat', { name: r.name, value: r.available ? t('common.available') : t('agents.unavailable2', { value: r.reason ? t('agents.valueFormat2', { value: REASON_TEXT[r.reason] ?? r.reason }) : '' }) })}</li>)}
      </ul> : null}
      {canManage ? <div className="action-row">
        <button type="button" className="button secondary" disabled={busy} onClick={() => void reconcile()}>{busy ? t('agents.checking') : t('agents.checkAgain2')}</button>
        {link.projectId && link.status !== 'archived' ? <button type="button" className="button secondary" disabled={busy} onClick={() => link.projectId && void archive(link.projectId)}>{t('agents.archiveSubprojectPermanently')}</button> : null}
        <span className="muted">{t('agents.checkingAgainUsesTheExistingMapping')}</span>
      </div> : null}
    </> : null}
  </section>;
}
