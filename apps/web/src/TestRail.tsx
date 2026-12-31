import { t } from './i18n';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import type { TestActivity } from './activity';
import { Loading, Notice } from './components';
import { BellIcon, ChevronRightIcon, CloseIcon, FilterIcon, RefreshIcon, SearchIcon } from './icons';
import { formatShortDate } from './time';
import { MiniTrail } from './trail';
import type { Test } from './types';

const pageSize = 40;
const searchShortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K';
const filters = ['all', 'running', 'bad', 'unread'] as const;
type Filter = typeof filters[number];
const filterLabels: Record<Filter, string> = { get all() { return t('shell.all'); }, get running() { return t('shell.inProgress2'); }, get bad() { return t('common.failed'); }, get unread() { return t('shell.unread'); } };

interface Props {
  field: RefObject<HTMLInputElement | null>;
  tests: Test[];
  tags: string[];
  activity: Record<string, TestActivity>;
  selectedId?: string;
  creating: boolean;
  loading: boolean;
  initializing: boolean;
  activityError?: string;
  error?: string;
  onPick: (test: Test) => void;
  onRefresh: () => void;
  children: ReactNode;
}

// Keep keystrokes local: typing here must not render the open editor or report.
export function TestRail({ field, tests, tags, activity, selectedId, creating, loading, initializing, activityError, error, onPick, onRefresh, children }: Props) {
  const [search, setSearch] = useState('');
  const [tag, setTag] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const [page, setPage] = useState(0);
  const scroller = useRef<HTMLDivElement>(null);
  const activeTag = tags.includes(tag) ? tag : '';
  const query = search.trim().toLocaleLowerCase();
  const narrowed = Boolean(query || activeTag || filter !== 'all');
  useEffect(() => { if (tag && !activeTag) setTag(''); }, [tag, activeTag]);

  const index = useMemo(() => tests.map(test => {
    const labels = test.tags.map(value => `#${value} ${value}`).join(' ');
    return `${test.name} ${test.description} ${labels}`.toLocaleLowerCase();
  }), [tests]);
  const matches = useMemo(() => tests.filter((test, i) =>
    (!activeTag || test.tags.includes(activeTag)) && (!query || index[i].includes(query)) &&
    (filter === 'all' || activity[test.id]?.[filter])
  ), [tests, index, query, activeTag, filter, activity]);

  const lastPage = Math.max(0, Math.ceil(matches.length / pageSize) - 1);
  const current = Math.min(page, lastPage);
  const start = current * pageSize;
  const visible = matches.slice(start, start + pageSize);
  const previousSelection = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    if (page !== current) setPage(current);
    if (scroller.current) scroller.current.scrollTop = 0;
  }, [page, current, query, activeTag, filter]);
  useLayoutEffect(() => {
    if (!selectedId) { previousSelection.current = undefined; return; }
    if (previousSelection.current === selectedId) return;
    const position = matches.findIndex(test => test.id === selectedId);
    if (position < 0) return;
    const target = Math.floor(position / pageSize);
    if (target !== current) { setPage(target); return; }
    previousSelection.current = selectedId;
    scroller.current?.querySelector('.selected')?.scrollIntoView({ block: 'nearest' });
  }, [selectedId, matches, current]);

  function clearFilters() {
    setSearch(''); setTag(''); setFilter('all'); setPage(0);
    field.current?.focus();
  }

  return <>
    <div className="rail-test-controls">
      <h2 id="rail-test-title" className="sr-only">{t('shell.tests2')}</h2>
      <div className="rail-filters">
        <label className="search-label"><span className="sr-only">{t('shell.searchTests')}</span>
          <SearchIcon /><input ref={field} type="search" value={search} placeholder={t('shell.search')} aria-keyshortcuts="Meta+K Control+K"
            onChange={event => { setSearch(event.target.value); setPage(0); }}
            onKeyDown={event => {
              // 組字中的 Enter 是選字，不是開啟結果。
              if (event.key !== 'Enter' || event.nativeEvent.isComposing || !query || !visible.length || creating) return;
              event.preventDefault();
              onPick(visible[0]);
            }} />
          <kbd aria-hidden="true">{searchShortcut}</kbd>
        </label>
        {tags.length > 0 && <label className={`rail-tag-select${activeTag ? ' active' : ''}`} title={activeTag ? `#${activeTag}` : t('shell.filterByTag')}>
          <span className="sr-only">{t('shell.filterTestsByTag')}</span>
          <FilterIcon />
          <select className="ds-native" value={activeTag} onChange={event => { setTag(event.target.value); setPage(0); }}>
            <option value="">{t('shell.allTags')}</option>
            {tags.map(value => <option key={value} value={value}>#{value}</option>)}
          </select>
        </label>}
        <button type="button" className="rail-link rail-refresh" aria-label={t('shell.refreshTestList')} title={t('shell.refreshTestList')} disabled={loading || creating} onClick={onRefresh}><RefreshIcon /></button>
      </div>
      {tests.length > 0 && <div className="rail-states" role="group" aria-label={t('shell.filterByTestStatus')}>
        {filters.map((key) => <button key={key} type="button" aria-pressed={filter === key}
          onClick={() => { setFilter(key); setPage(0); }}>{filterLabels[key]}</button>)}
      </div>}
      {narrowed && <div className="rail-filter-summary">
        {activeTag && <span className="active-tag" title={activeTag}>#{activeTag}</span>}
        <span role="status">{t('shell.of', { count: matches.length, count2: tests.length })}</span>
        <button type="button" className="rail-link" onClick={clearFilters}><CloseIcon />{t('shell.clearFilters')}</button>
      </div>}
    </div>
    <div className="rail-scroll" ref={scroller}>
      {children}
      {loading && !tests.length && <Loading text={t('shell.loadingTests')} />}
      {error && <Notice message={error} retry={onRefresh} />}
      {!loading && !error && !tests.length && <p className="rail-empty">{t('shell.noTestsYetSelectAddTest')}</p>}
      {filter !== 'all' && (initializing || activityError)
        ? <p role="status" className="rail-empty">{activityError ? t('shell.couldNotUpdateActivityRetryingAutomatically') : t('shell.updatingTestStatus')}</p>
        : tests.length > 0 && !matches.length && <p className="rail-empty">{t('shell.noMatchingTestsChangeTheKeyword')}</p>}
      <ul className="test-list" aria-labelledby="rail-test-title">
        {visible.map((test, i) => {
          const info = activity[test.id];
          const selected = selectedId === test.id;
          const timestamp = info.formalAt ? Date.parse(info.formalAt) : NaN;
          return <li key={test.id} aria-posinset={start + i + 1} aria-setsize={matches.length}>
            <button type="button" className={`test-item${selected ? ' selected' : ''}${info.running ? ' running' : ''}${info.unread ? ' unread' : ''}`}
              disabled={creating} aria-current={selected ? 'true' : undefined} onClick={() => onPick(test)}>
              <span className="test-name"><span title={test.name}>{test.name}</span>
                {info.unreadAuthor ? <span className="case-result-bell" role="img" aria-label={t('shell.notViewedYet', { unreadAuthor: info.unreadAuthor })} title={t('shell.notViewedYet', { unreadAuthor: info.unreadAuthor })}><BellIcon /></span>
                  : info.unread ? <span className="unread-light" role="img" aria-label={t('shell.newResults')} /> : null}
              </span>
              <span className="test-meta">
                <span className={`test-state${info.bad ? ' bad' : ''}`}>{info.label}</span>
                {Number.isFinite(timestamp) && <time dateTime={info.formalAt} title={t('shell.latestPublishedRun')}>{formatShortDate(info.formalAt)}</time>}
                {info.stages.length > 0 && <MiniTrail stages={info.stages} bad={info.bad} />}
              </span>
            </button>
          </li>;
        })}
      </ul>
    </div>
    {lastPage > 0 && <div className="rail-pages" role="group" aria-label={t('shell.testListPages')}>
      <button className="rail-link" aria-label={t('shell.previousPageOfTests')} type="button" disabled={!current} onClick={() => setPage(current - 1)}><ChevronRightIcon /></button>
      <span role="status">{t('shell.of2', { value: start + 1, value2: start + visible.length, count: matches.length })}</span>
      <button className="rail-link" aria-label={t('shell.nextPageOfTests')} type="button" disabled={current === lastPage} onClick={() => setPage(current + 1)}><ChevronRightIcon /></button>
    </div>}
  </>;
}
