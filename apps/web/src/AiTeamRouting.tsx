import { useCallback, useState } from 'react';
import { useAiMutation } from './TeamManagementUI';
import type { AiTeamApi, TeamRouting, TeamRunKind } from './aiTeamTypes';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import { TEAM_RUN_KINDS } from './types';

export const teamRunKindLabels: Record<TeamRunKind, string> = {
  author: 'AI 撰寫', run: '正式執行', validation: '草稿驗證',
};

export function AiTeamRouting({ api, workspaceId, active, onAccessChanged }: {
  api: AiTeamApi; workspaceId: string; active: boolean; onAccessChanged: () => void;
}) {
  const load = useCallback((signal: AbortSignal) => api.getRouting(workspaceId, signal), [api, workspaceId]);
  const routing = useResource(load, true);
  const mutation = useAiMutation(onAccessChanged, routing.retry);
  const [draft, setDraft] = useState<TeamRouting>();
  const [saved, setSaved] = useState(false);
  const busy = routing.loading || mutation.busy;
  const value = draft ?? routing.data;
  const stale = !!draft && routing.data?.revision !== draft.revision;
  const changed = !!draft && (draft.runKinds.length !== routing.data?.runKinds.length ||
    draft.runKinds.some((kind) => !routing.data?.runKinds.includes(kind)));

  return <section className="ai-panel ai-stack">
    <h3>Workspace 團隊路由</h3>
    <p className="muted">所選類型的新工作會交由團隊派工。已入列的工作沿用原路由。</p>
    {routing.error ? <Notice message={routing.error} retry={routing.retry} /> : null}
    {routing.loading && !value ? <Loading text="正在載入團隊路由…" /> : null}
    {mutation.error ? <Notice message={mutation.error} /> : null}
    {stale ? <Notice message="路由版本已變更，請確認最新設定。" retryLabel="使用最新版本" retry={() => {
      setDraft(undefined);
      mutation.setError(undefined);
    }} /> : null}
    {value ? <form className="ai-stack" method="post" onSubmit={(event) => {
      event.preventDefault();
      if (!draft || !changed || !active || busy || stale) return;
      void mutation.submit(async (signal) => {
        const next = await api.setRouting(workspaceId, { revision: draft.revision, runKinds: draft.runKinds }, signal);
        if (signal.aborted) return;
        routing.updateData(() => next);
        setDraft(undefined);
        setSaved(true);
      });
    }}>
      <fieldset className="ai-fieldset" disabled={!active || busy || stale}>
        <legend>啟用團隊派工的工作類型</legend>
        {TEAM_RUN_KINDS.map((kind) => <label key={kind}>
          <input type="checkbox" checked={value.runKinds.includes(kind)} onChange={(event) => {
            const checked = event.target.checked;
            setDraft({ ...value, runKinds: checked ? [...value.runKinds, kind] : value.runKinds.filter((entry) => entry !== kind) });
            setSaved(false);
            mutation.setError(undefined);
          }} />{teamRunKindLabels[kind]}
        </label>)}
      </fieldset>
      {!active ? <p className="muted">使用中的 Workspace 可以調整團隊路由。</p> : null}
      <button type="submit" className="button secondary ai-fit" disabled={!active || busy || stale || !changed}>儲存團隊路由</button>
    </form> : null}
    <p className="access-note" role="status">{saved ? '已儲存團隊路由。' : ''}</p>
  </section>;
}
