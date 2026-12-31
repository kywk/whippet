import { t } from './i18n';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import './management-directory.css';
import { ArchiveIcon, RefreshIcon, UsersIcon } from './icons';
import { WorkspaceNameForm } from './WorkspaceNameForm';
import type { ArchiveImpact, ManagedWorkspace, ManagedWorkspaceApi, WorkspaceArchiveMode, WorkspaceManagement } from './types';

const stateLabels = { get active() { return t('admin.active'); }, get archiving() { return t('admin.archiving'); }, get archived() { return t('common.archived'); } };
const impactLabels = {
  get queuedRuns() { return t('admin.queuedWork'); }, get activeRuns() { return t('admin.runningWork'); }, get externalClaims() { return t('admin.externalWork'); }, get browserLeases() { return t('admin.browserLeases'); },
  get unreleasedRunSlots() { return t('admin.runSlotsNotReleased'); },
} satisfies Record<keyof ArchiveImpact, string>;
const impactKeys = Object.keys(impactLabels) as (keyof ArchiveImpact)[];

function ImpactCounts({ impact }: { impact: ArchiveImpact }) {
  return <dl className="workspace-impact-counts">
    {impactKeys.map((key) => <div key={key} className={impact[key] > 0 ? 'has-impact' : undefined}><dt>{impactLabels[key]}</dt><dd>{impact[key]}</dd></div>)}
  </dl>;
}

type ArchiveAction = 'archive' | 'cancel' | 'restore';

function canApply(action: ArchiveAction, management: WorkspaceManagement) {
  if (action === 'archive') return management.state === 'active';
  if (action === 'restore') return management.state === 'archived';
  return management.state === 'archiving' && management.archiveMode === 'drain';
}

export function SiteWorkspaceDetail({ api, workspaceId, onMembers, onOpenWorkspace, onAccessChanged }: {
  api: ManagedWorkspaceApi;
  workspaceId: string;
  onMembers: () => void;
  onOpenWorkspace: () => void;
  onAccessChanged: () => void;
}) {
  const load = useCallback((signal: AbortSignal) => api.get(workspaceId, signal), [api, workspaceId]);
  const { data, loading, error, retry, updateData } = useResource(load, true);
  const [renaming, setRenaming] = useState(false);
  const [action, setAction] = useState<ArchiveAction>();
  const [saved, setSaved] = useState<'name' | 'archive' | 'restore'>();
  const heading = useRef<HTMLHeadingElement>(null);
  const workspace = data?.workspace;
  const management = workspace?.management;
  const state = management?.state;
  const busy = loading || Boolean(error);
  const note = saved === 'name' ? t('admin.workspaceNameUpdated')
    : saved === 'restore' && state === 'active' ? t('admin.workspaceRestored')
    : saved === 'archive' && state === 'archived' ? t('admin.workspaceArchived')
    : saved === 'archive' && state === 'archiving' ? t('admin.archivingStartedWaitingForWorkTo') : '';

  useEffect(() => { heading.current?.focus(); }, []);
  useEffect(() => {
    if (state !== 'archiving' || loading || renaming || action) return;
    const timer = window.setInterval(() => { if (!document.hidden) retry(); }, 3000);
    return () => window.clearInterval(timer);
  }, [state, loading, renaming, action, retry]);

  async function save(change: Promise<ManagedWorkspace>, signal: AbortSignal) {
    try {
      const updated = await change;
      if (!signal.aborted) {
        updateData(() => updated);
        onAccessChanged();
      }
    } catch (cause) {
      if (!signal.aborted && cause instanceof ApiError && cause.status === 409) {
        retry();
        if (cause.code === 'stale_revision') throw new Error(t('admin.theWorkspacesAdminStatusChangedAnd'));
      }
      throw cause;
    }
  }

  return <section className="access-view workspace-detail" aria-labelledby="workspace-management-title">
    <header className="ds-head">
      <div>
        <h1 id="workspace-management-title" className="ds-title" ref={heading} tabIndex={-1}>{workspace?.name ?? t('admin.workspaceDetails')}</h1>
        {workspace ? <p className="access-subtitle identifier muted">{workspace.id}</p> : null}
      </div>
      <div className="ds-actions">
        <button type="button" className="button secondary" disabled={loading || renaming || Boolean(action)} onClick={retry}><RefreshIcon />{t('common.reload')}</button>
        {workspace?.permissions.manageMembers ? <button type="button" className="button secondary" onClick={onMembers}><UsersIcon />{t('admin.manageMembers2')}</button> : null}
        {workspace?.permissions.manageTests && state !== 'archived' ? <button type="button" className="button quiet" onClick={onOpenWorkspace}>{t('admin.openWorkbench')}</button> : null}
      </div>
    </header>
    {error ? <Notice message={error} retry={retry} /> : null}
    {loading && !data ? <Loading text={t('admin.loadingWorkspaceDetails')} /> : null}
    <p className="access-note" role="status">{note}</p>
    {data && workspace && management ? <>
      <section className="workspace-management-panel" aria-labelledby="workspace-name-title">
        <header><h2 id="workspace-name-title">{t('admin.name')}</h2>
          {!renaming ? <button type="button" className="button secondary" disabled={busy} onClick={() => { setSaved(undefined); setRenaming(true); }}>{t('admin.rename')}</button> : null}
        </header>
        {renaming ? <WorkspaceNameForm action="rename" initialName={workspace.name} disabled={busy} onCancel={() => setRenaming(false)} onAccessChanged={onAccessChanged}
          onSave={async (name, signal) => {
            await save(api.rename(workspaceId, management.revision, name, signal), signal);
            if (!signal.aborted) { setSaved('name'); setRenaming(false); }
          }} /> : <p className="muted">{t('admin.thisNameAppearsInTheWorkspace')}</p>}
      </section>
      <section className="workspace-management-panel archive-panel" aria-labelledby="workspace-archive-title">
        <header><h2 id="workspace-archive-title">{t('admin.archiveWorkspace')}</h2>
          <span className="ds-status" data-tone={state === 'archiving' ? 'warning' : state === 'archived' ? undefined : 'success'}>{stateLabels[management.state]}</span>
        </header>
        {management.archivedAt ? <p className="muted">{t('admin.archivedOn', { date: formatDate(management.archivedAt) })}</p> : management.archiveStartedAt
          ? <p className="muted">{t('admin.archivingStarted', { date: formatDate(management.archiveStartedAt), value: management.archiveMode === 'drain' ? t('admin.waitingForWorkToFinish') : t('admin.cancelWorkAndWaitForRelease') })}</p> : null}
        <h3>{t('admin.whatArchivingAffects')}</h3>
        <ImpactCounts impact={data.impact} />
        <p className="muted">{t('admin.onePieceOfWorkCanBe')}</p>
        <div className="action-row site-workspace-actions">
          {canApply('archive', management) ? <button type="button" className="button danger-outline" disabled={busy || renaming} onClick={() => setAction('archive')}><ArchiveIcon />{t('admin.archiveWorkspace2')}</button> : null}
          {canApply('cancel', management) ? <button type="button" className="button danger-outline" disabled={busy || renaming} onClick={() => setAction('cancel')}>{t('admin.cancelWorkInstead')}</button> : null}
          {canApply('restore', management) ? <button type="button" className="button secondary" disabled={busy || renaming} onClick={() => setAction('restore')}>{t('admin.restoreWorkspace')}</button> : null}
        </div>
      </section>
      {action ? <ArchiveDialog action={action} data={data} loading={busy} onClose={() => setAction(undefined)} onAccessChanged={onAccessChanged}
        onConfirm={async (mode, signal) => {
          setSaved(undefined);
          const change = action === 'restore' ? api.restore(workspaceId, management.revision, signal) : api.archive(workspaceId, management.revision, mode, signal);
          await save(change, signal);
          if (signal.aborted) return;
          setSaved(action === 'restore' ? 'restore' : 'archive');
          setAction(undefined);
        }} /> : null}
    </> : null}
  </section>;
}

function ArchiveDialog({ action, data, loading, onClose, onConfirm, onAccessChanged }: {
  action: ArchiveAction;
  data: ManagedWorkspace;
  loading: boolean;
  onClose: () => void;
  onConfirm: (mode: WorkspaceArchiveMode, signal: AbortSignal) => Promise<void>;
  onAccessChanged: () => void;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const returnButton = useRef<HTMLButtonElement>(null);
  const request = useRef<AbortController | null>(null);
  const titleId = useId();
  const descriptionId = useId();
  const [mode, setMode] = useState<WorkspaceArchiveMode>(action === 'cancel' ? 'cancel' : 'drain');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const available = canApply(action, data.workspace.management);
  const restoring = action === 'restore';
  const title = restoring ? t('admin.restoreWorkspace') : action === 'cancel' ? t('admin.cancelRunningWork') : t('admin.archiveWorkspace2');

  useEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    returnButton.current?.focus();
    return () => { request.current?.abort(); dialog?.close(); };
  }, []);

  async function confirm() {
    if (!available || loading || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError(undefined);
    try { await onConfirm(mode, controller.signal); }
    catch (cause) {
      if (controller.signal.aborted) return;
      setError(errorMessage(cause));
      if (cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) onAccessChanged();
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <dialog ref={dialogRef} className="script-edit-dialog workspace-archive-dialog" aria-labelledby={titleId} aria-describedby={descriptionId}
    onCancel={(event) => { event.preventDefault(); if (!busy) onClose(); }}>
    <h2 id={titleId}>{title}</h2>
    <p id={descriptionId}>{t('admin.nameFormat', { name: data.workspace.name })}{restoring ? t('admin.afterRestoringTheWorkspaceCanAccept')
      : action === 'cancel' ? t('admin.workInProgressAndBrowserLeases')
      : t('admin.newWorkStopsAndQueuedWork')}</p>
    {!restoring ? <ImpactCounts impact={data.impact} /> : null}
    {!available ? <Notice message={t('admin.theStatusChangedCloseThisWindow')} /> : error ? <Notice message={error} /> : null}
    <form onSubmit={(event) => { event.preventDefault(); void confirm(); }}>
      {action === 'archive' ? <fieldset className="workspace-archive-modes" disabled={busy || loading || !available}>
        <legend>{t('admin.runningWorkAndExistingLeases')}</legend>
        <label><input type="radio" name="mode" value="drain" checked={mode === 'drain'} onChange={() => setMode('drain')} />{t('admin.waitForThemToFinish')}</label>
        <label><input type="radio" name="mode" value="cancel" checked={mode === 'cancel'} onChange={() => setMode('cancel')} />{t('admin.cancelAndWaitForRelease')}</label>
      </fieldset> : null}
      <div className="action-row site-workspace-actions">
        <button type="button" className="button secondary" ref={returnButton} disabled={busy} onClick={onClose}>{t('admin.back')}</button>
        <button type="submit" className={`button ${restoring ? 'primary' : 'danger-button'}`} disabled={busy || loading || !available}>
          {busy ? t('common.sending') : restoring ? t('admin.restore') : action === 'cancel' ? t('admin.cancelWork') : t('admin.archiveTest')}
        </button>
      </div>
    </form>
  </dialog>;
}
