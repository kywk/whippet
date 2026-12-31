import { t } from './i18n';
import { type ReactNode, useCallback, useState } from 'react';
import { Loading, Notice, StatusBadge } from './components';
import { useResource } from './hooks';
import type { Test, WhippetApi } from './types';
import './platform-preview.css';

const kindNames: Record<string, string> = { get setup() { return t('shell.setup'); }, get step() { return t('shell.action'); }, get page() { return t('shell.pageAction'); } };

interface CatalogProps {
  api: WhippetApi; workspaceId: string; testsById: ReadonlyMap<string, Test>;
  onOpenTest: (test: Test) => void; action?: ReactNode; children?: ReactNode;
}

/** 已發佈共用步驟的唯讀清單與詳情。action 為頁首的建立按鈕，children 為建立表單。 */
export function ModuleCatalog({ api, workspaceId, testsById, onOpenTest, action, children }: CatalogProps) {
  const load = useCallback((signal: AbortSignal) => api.listCatalog(workspaceId, signal), [api, workspaceId]);
  const catalog = useResource(load);
  const [selectedId, setSelectedId] = useState('');
  const [query, setQuery] = useState('');
  const term = query.trim().toLowerCase();
  const filtered = (catalog.data ?? []).filter(({ name, module }) =>
    `${name} ${module.slug} ${module.moduleKind} ${kindNames[module.moduleKind] ?? ''}`.toLowerCase().includes(term));
  const selected = filtered.find((item) => item.versionId === selectedId) ?? filtered[0];
  return <div className="platform-preview" aria-label={t('shell.sharedSteps')}>
    <header className="ds-head">
      <div><h1 className="ds-title">{t('shell.sharedSteps')}</h1><p className="ds-lead">{t('shell.publishedStepsInThisWorkspaceThat')}</p></div>
      <div className="ds-actions">{action}<button className="button secondary" disabled={catalog.loading} onClick={catalog.retry}>{t('common.reload')}</button></div>
    </header>
    {children}
    {catalog.loading ? <Loading text={t('shell.loadingSharedSteps')} /> : null}
    {catalog.error ? <Notice message={t('shell.couldNotLoadSharedStepsSo', { error: catalog.error })} retry={catalog.retry} /> : null}
    {catalog.data ? <>
      <label className="platform-field">{t('shell.searchSharedSteps')}
        <input type="search" className="text-input" value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t('shell.nameSlugOrType')} />
      </label>
      {filtered.length === 0 ? <p role="status">{catalog.data.length ? t('shell.noMatchingSharedSteps') : t('shell.thisWorkspaceHasNoPublishedShared')}</p> : null}
      {selected ? <div className="platform-catalog">
        <section className="ds-panel"><div className="ds-panel-head"><h2>{t('shell.publishedSharedSteps')}</h2></div>
          <ul className="platform-modules">{filtered.map((item) => <li key={item.versionId}>
            <button aria-pressed={item.versionId === selected.versionId} onClick={() => setSelectedId(item.versionId)}>
              <strong>{item.name}</strong><span>{kindNames[item.module.moduleKind] ?? item.module.moduleKind}</span><code>@lib/{item.module.slug}</code>
            </button>
          </li>)}</ul>
        </section>
        <section className="ds-panel"><div className="ds-panel-head"><h2>{selected.name}</h2></div>
          <p>{selected.description || t('shell.noDescription')}</p>
          <dl className="ds-facts">
            <dt>{t('shell.input')}</dt><dd>{selected.module.inputs || t('shell.notProvided')}</dd>
            <dt>{t('shell.returns')}</dt><dd>{selected.module.returns || t('shell.notProvided')}</dd>
            <dt>{t('shell.stateBefore')}</dt><dd>{selected.module.preconditions || t('shell.notProvided')}</dd>
            <dt>{t('shell.stateAfter')}</dt><dd>{selected.module.postconditions || t('shell.notProvided')}</dd>
            <dt>{t('common.validation')}</dt><dd>{selected.validationStatus ? <StatusBadge status={selected.validationStatus} /> : <span className="muted">{t('shell.noValidationStatus')}</span>}</dd>
          </dl>
          <h3>{t('shell.usedByTests')}</h3>
          {selected.referencedBy.length ? <ul className="platform-references">{selected.referencedBy.map(({ testId, versionId }) => {
            const test = testsById.get(testId);
            return <li key={`${testId}:${versionId}`}>{test
              ? <button type="button" className="link-button" onClick={() => onOpenTest(test)}>{test.name}</button>
              : <span className="identifier">{t('shell.test2', { testId })}</span>}</li>;
          })}</ul> : <p className="muted">{t('shell.notUsedByAnyTest')}</p>}
          <p className="muted">{t('shell.newVersionsOfASharedStep')}</p>
          <details className="advanced-info"><summary>{t('common.moreDetails')}</summary>
            <code className="platform-signature">{selected.module.signature}</code>
            <p className="identifier">{t('shell.pinnedVersion', { versionId: selected.versionId })}</p>
            <p className="identifier">{selected.validationRunId ? t('shell.validationRun', { validationRunId: selected.validationRunId }) : t('shell.noValidationRun')}</p>
          </details>
        </section>
      </div> : null}
    </> : null}
  </div>;
}
