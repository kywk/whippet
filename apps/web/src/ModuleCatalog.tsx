import { type ReactNode, useCallback, useState } from 'react';
import { Loading, Notice, StatusBadge } from './components';
import { useResource } from './hooks';
import type { Test, WhippetApi } from './types';
import './platform-preview.css';

const kindNames: Record<string, string> = { setup: '前置準備', step: '操作步驟', page: '頁面操作' };

interface CatalogProps {
  api: WhippetApi; workspaceId: string; testsById: ReadonlyMap<string, Test>;
  onOpenTest: (test: Test) => void; children?: ReactNode;
}

/** 已發佈共用步驟的唯讀清單與詳情。children 為建立表單。 */
export function ModuleCatalog({ api, workspaceId, testsById, onOpenTest, children }: CatalogProps) {
  const load = useCallback((signal: AbortSignal) => api.listCatalog(workspaceId, signal), [api, workspaceId]);
  const catalog = useResource(load);
  const [selectedId, setSelectedId] = useState('');
  const [query, setQuery] = useState('');
  const term = query.trim().toLowerCase();
  const filtered = (catalog.data ?? []).filter(({ name, module }) =>
    `${name} ${module.slug} ${module.moduleKind} ${kindNames[module.moduleKind] ?? ''}`.toLowerCase().includes(term));
  const selected = filtered.find((item) => item.versionId === selectedId) ?? filtered[0];
  return <div className="platform-preview" aria-label="共用步驟庫">
    <header className="platform-heading">
      <div><h1>共用步驟庫</h1><p className="muted">此工作區已發佈、可在測試中重用的步驟。</p></div>
      <button className="button secondary" disabled={catalog.loading} onClick={catalog.retry}>重新載入</button>
    </header>
    {children}
    {catalog.loading ? <Loading text="正在載入共用步驟…" /> : null}
    {catalog.error ? <Notice message={`無法載入共用步驟，暫時不能確認是否可用。${catalog.error}`} retry={catalog.retry} /> : null}
    {catalog.data ? <>
      <label className="platform-field">搜尋共用步驟
        <input type="search" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="名稱、slug 或類型" />
      </label>
      {filtered.length === 0 ? <p role="status">{catalog.data.length ? '沒有符合的共用步驟。' : '此工作區尚無已發佈的共用步驟。'}</p> : null}
      {selected ? <div className="platform-catalog">
        <section className="platform-card"><h2>已發佈共用步驟</h2>
          <ul className="platform-modules">{filtered.map((item) => <li key={item.versionId}>
            <button aria-pressed={item.versionId === selected.versionId} onClick={() => setSelectedId(item.versionId)}>
              <strong>{item.name}</strong><span>{kindNames[item.module.moduleKind] ?? item.module.moduleKind}</span><code>@lib/{item.module.slug}</code>
            </button>
          </li>)}</ul>
        </section>
        <section className="platform-card"><h2>{selected.name}</h2>
          <p>{selected.description || '未提供說明。'}</p>
          <dl className="platform-facts">
            <dt>輸入</dt><dd>{selected.module.inputs || '未提供'}</dd>
            <dt>回傳</dt><dd>{selected.module.returns || '未提供'}</dd>
            <dt>前置狀態</dt><dd>{selected.module.preconditions || '未提供'}</dd>
            <dt>後置狀態</dt><dd>{selected.module.postconditions || '未提供'}</dd>
            <dt>驗證</dt><dd>{selected.validationStatus ? <StatusBadge status={selected.validationStatus} /> : <span className="muted">未提供驗證狀態</span>}</dd>
          </dl>
          <h3>使用中的測試</h3>
          {selected.referencedBy.length ? <ul className="platform-references">{selected.referencedBy.map(({ testId, versionId }) => {
            const test = testsById.get(testId);
            return <li key={`${testId}:${versionId}`}>{test
              ? <button type="button" className="link-button" onClick={() => onOpenTest(test)}>{test.name}</button>
              : <span className="identifier">測試 {testId}</span>}</li>;
          })}</ul> : <p className="muted">尚無測試使用。</p>}
          <p className="muted">共用步驟升版不影響既有測試。要改用新版，請調整測試並重新驗證。</p>
          <details className="advanced-info"><summary>進階資訊</summary>
            <code className="platform-signature">{selected.module.signature}</code>
            <p className="identifier">固定版本 {selected.versionId}</p>
            <p className="identifier">{selected.validationRunId ? `驗證 Run ${selected.validationRunId}` : '未提供驗證 Run'}</p>
          </details>
        </section>
      </div> : null}
    </> : null}
  </div>;
}
