import { t } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, isProtectedCredentialTransport } from './api';
import { Notice } from './components';
import { CapabilityStatus } from './WorkspaceSettings';
import type { WhippetApi, WorkspaceAccountCredentials, WorkspaceDetail } from './types';

export function WorkspaceCredentials({ api, apiBase, workspace, contextRevision, blocked, onGuardChange, onRefresh }: {
  api: WhippetApi; apiBase: string; workspace: WorkspaceDetail; contextRevision?: number; blocked: boolean;
  onGuardChange: (state: { dirty: boolean; busy: boolean }) => void; onRefresh: (proposalId?: string) => Promise<void>;
}) {
  const [selected, setSelected] = useState<string>();
  const guard = useRef({ dirty: false, busy: false });
  const reportGuard = useCallback((state: { dirty: boolean; busy: boolean }) => { guard.current = state; onGuardChange(state); }, [onGuardChange]);
  const draft = workspace.currentProposal;
  const editable = !draft || (draft.status === 'pending' && draft.baseRevision === workspace.revision && draft.contextRevision === contextRevision);
  const definitions = [...(workspace.settings?.loginRoles ?? []), ...(workspace.currentProposal?.content.loginRoles ?? [])];
  const accounts = draft ? draft.content.testAccounts.map((account) => ({
    id: account.accountId, label: `${account.name} · ${account.role}`, purpose: account.purpose,
    status: draft.accountCredentials.find((item) => item.accountId === account.accountId),
  })) : workspace.roles.map((role) => ({
    id: role.roleId, label: definitions.find((definition) => definition.roleId === role.roleId)?.name ?? role.roleId,
    purpose: '', status: role,
  }));
  const account = accounts.find((item) => item.id === selected) ?? accounts[0];
  const protectedTransport = isProtectedCredentialTransport(apiBase, window.location.href);
  const blockedWrite = blocked || !editable || !workspace.permissions.manageSettings || workspace.management.state !== 'active';
  return <section className="workspace-credentials" aria-labelledby="workspace-credentials-title">
    <h3 id="workspace-credentials-title">{t('settings.privateSignInDetails')}</h3>
    {!draft ? <CapabilityStatus label={t('settings.roleSignIn')} capability={workspace.capabilities?.credentialLogin} /> : null}
    <p className="inline-hint">{t('settings.enterCredentialsHereUseTheConversation', { value: draft ? t('settings.credentialsAreStoredInThisProposal') : t('settings.updateTheSignInDetailsOf') })}</p>
    {!protectedTransport ? <Notice message={t('settings.thisConnectionIsNotSecureSo')} /> : null}
    {!workspace.secretsAvailable ? <p className="blocked-hint">{t('settings.theSecretStorageServiceIsNot')}</p> : null}
    {!editable ? <p className="blocked-hint">{t('settings.setTheCredentialsInTheProposal')}</p> : null}
    {account ? <>
      <label className="settings-field">{draft ? t('settings.testAccount') : t('settings.signInRole')}
        <select className="text-input" value={account.id} disabled={guard.current.busy} onChange={(event) => {
          if (guard.current.dirty && !window.confirm(t('settings.switchingAccountsClearsCredentialsYouHave'))) return;
          setSelected(event.target.value);
        }}>{accounts.map((item) => <option key={item.id} value={item.id}>{item.label} · {item.status ? item.status.configured ? t('settings.setUp') : t('common.notSet') : t('settings.waitingToSync')}</option>)}</select>
      </label>
      {account.purpose ? <p className="summary-content">{account.purpose}</p> : null}
      <p className="identifier version-id">{draft ? t('settings.accountId') : t('settings.role')} {account.id}</p>
      {account.status ? <CredentialForm key={`${draft?.id ?? 'workspace'}:${account.id}`} status={account.status}
        canSave={workspace.secretsAvailable} blocked={blockedWrite || !protectedTransport} draft={Boolean(draft)}
        onSave={(input, signal) => draft
          ? api.saveWorkspaceProposalCredentials(workspace.id, draft.id, account.id, { ...input, baseRevision: draft.baseRevision }, signal)
          : api.saveWorkspaceCredentials(workspace.id, account.id, input, signal)}
        onRevoke={(expectedSecretVersion, signal) => draft
          ? api.revokeWorkspaceProposalCredentials(workspace.id, draft.id, account.id, { baseRevision: draft.baseRevision, expectedSecretVersion }, signal)
          : api.revokeWorkspaceCredentials(workspace.id, account.id, expectedSecretVersion, signal)}
        onGuardChange={reportGuard} onRefresh={() => onRefresh(draft?.id)}
      /> : <p className="blocked-hint">{t('settings.reloadTheSetupConversationToGet')}</p>}
    </> : <p className="mode-empty">{t('settings.addTheTestAccountsNameRole')}</p>}
  </section>;
}

function CredentialForm({ status, canSave, blocked, draft, onSave, onRevoke, onGuardChange, onRefresh }: {
  status: Pick<WorkspaceAccountCredentials, 'configured' | 'secretVersion'>; canSave: boolean; blocked: boolean; draft: boolean;
  onSave: (input: { expectedSecretVersion: number; username: string; password: string }, signal: AbortSignal) => Promise<unknown>;
  onRevoke: (version: number, signal: AbortSignal) => Promise<unknown>;
  onGuardChange: (state: { dirty: boolean; busy: boolean }) => void; onRefresh: () => Promise<void>;
}) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState<'save' | 'revoke'>();
  const [error, setError] = useState<string>();
  const [message, setMessage] = useState<string>();
  const [syncRequired, setSyncRequired] = useState(false);
  const lock = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const dirty = Boolean(username || password);
  useEffect(() => { onGuardChange({ dirty, busy: Boolean(busy) }); return () => onGuardChange({ dirty: false, busy: false }); }, [dirty, busy, onGuardChange]);
  useEffect(() => () => controller.current?.abort(), []);
  useEffect(() => { setSyncRequired(false); }, [status]);
  async function act(kind: 'save' | 'revoke', event?: FormEvent) {
    event?.preventDefault();
    if (lock.current || blocked || syncRequired || (kind === 'save' && (!canSave || !username || !password)) || (kind === 'revoke' && !status.configured)) return;
    if (kind === 'revoke' && !window.confirm(draft ? t('settings.removeThisAccountsSignInDetails') : t('settings.revokeThisRolesSignInDetails'))) return;
    lock.current = true; setBusy(kind); setError(undefined); setMessage(undefined);
    const request = new AbortController(); controller.current = request;
    try {
      const version = status.secretVersion ?? 0;
      if (kind === 'save') await onSave({ expectedSecretVersion: version, username, password }, request.signal);
      else await onRevoke(version, request.signal);
      if (request.signal.aborted) return;
      setUsername(''); setPassword(''); setSyncRequired(true);
      setMessage(kind === 'save' ? draft ? t('settings.savedVerifySignInForEach') : t('settings.signInDetailsSaved') : t('settings.signInDetailsRemoved'));
      try { await onRefresh(); } catch { setError(t('settings.theActionWentThroughButThe')); }
    } catch (cause) {
      if (request.signal.aborted) return;
      if (cause instanceof ApiError && cause.code === 'INVALID_CREDENTIAL_LENGTH') {
        setError(cause.message);
      } else if (cause instanceof ApiError && (cause.code === 'PROTECTED_TRANSPORT_REQUIRED' || cause.code === 'INSECURE_TRANSPORT')) {
        setError(t('settings.theServerRefusedTheConnectionUse'));
      } else {
        setSyncRequired(true);
        setError(cause instanceof ApiError && cause.status === 409 ? t('settings.theSignInDetailsOrProposal')
          : cause instanceof ApiError && cause.status === 403 ? t('settings.youDoNotHavePermissionTo')
          : t('settings.theResultIsNotConfirmedReload'));
      }
    } finally { lock.current = false; if (!request.signal.aborted) setBusy(undefined); }
  }
  return <form onSubmit={(event) => { void act('save', event); }} autoComplete="off">
    <p className="settings-meta">{t('settings.version', { value: status.configured ? t('settings.encryptedSignInDetailsSet') : t('settings.noSignInDetailsSet'), value2: status.secretVersion ?? t('settings.noneYet') })}</p>
    <fieldset className="settings-fieldset" disabled={!canSave || blocked || Boolean(busy) || syncRequired}><legend>{t('settings.privateCredentialFields')}</legend>
      <label className="settings-field">{t('settings.username')}<input name="username" className="text-input" value={username} onChange={(event) => setUsername(event.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} required /></label>
      <label className="settings-field">{t('settings.password')}<input name="password" className="text-input" type="password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="new-password" required /></label>
      <button className="button secondary" type="submit" disabled={!username || !password}>{busy === 'save' ? t('settings.saving') : t('settings.saveSignInDetails')}</button>
    </fieldset>
    <button className="button quiet" type="button" disabled={blocked || Boolean(busy) || syncRequired || !status.configured} onClick={() => { void act('revoke'); }}>{busy === 'revoke' ? t('settings.removing') : draft ? t('settings.removeFromProposal') : t('settings.revokeSignInDetails')}</button>
    {error ? <Notice message={error} /> : null}{message ? <p className="action-message" role="status">{message}</p> : null}
  </form>;
}
