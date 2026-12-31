import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { ApiError, errorMessage } from './api';
import { capabilityReason, scriptOriginLabel } from './capabilities';
import { formatDate, Loading, Notice } from './components';
import { AlertIcon, CloseIcon, LockIcon, PlusIcon } from './icons';
import { ScriptNotesDialog } from './ScriptNotesDialog';
import { MAX_TEST_TAGS, parseTagInput } from './tags';
import { VersionMarkdown } from './VersionMarkdown';
import type { Test, TestMetadataPatch, Version, WorkspaceCapability } from './types';

interface Props {
  test?: Test;
  version?: Version;
  loading: boolean;
  versionError?: string;
  executionCapability?: WorkspaceCapability;
  onRefreshVersion: () => void;
  runHistory: ReactNode;
  versionHistory: ReactNode;
  tags: string[];
  workspaceTags: string[];
  onSaveMetadata?: (patch: TestMetadataPatch, signal: AbortSignal) => Promise<void>;
}

export function TestOverview({ test, version, loading, versionError, executionCapability, onRefreshVersion, runHistory, versionHistory, tags, workspaceTags, onSaveMetadata }: Props) {
  const [tagInput, setTagInput] = useState('');
  const [savingTags, setSavingTags] = useState(false);
  const [tagError, setTagError] = useState<string>();
  const tagRequest = useRef<AbortController | null>(null);
  const [notes, setNotes] = useState<{ version: Version; metadataRevision: number }>();
  const metadataRevision = test?.metadataRevision;
  const aiTags = version?.suggestedTags?.filter((tag) => !tags.includes(tag)) ?? [];
  const suggestions = workspaceTags.filter((tag) => !tags.includes(tag) && !aiTags.includes(tag));
  const atLimit = tags.length >= MAX_TEST_TAGS;
  const canEditTags = Boolean(onSaveMetadata && metadataRevision) && !savingTags;
  const published = Boolean(test?.publishedVersionId);
  useEffect(() => () => tagRequest.current?.abort(), []);

  async function saveTags(next: string[], clearInput = false) {
    if (!onSaveMetadata || !metadataRevision || tagRequest.current) return;
    if (next.length > MAX_TEST_TAGS) {
      setTagError(t('test.eachTestCanHaveUpTo', { mAX_TEST_TAGS: MAX_TEST_TAGS }));
      return;
    }
    if (next.length === tags.length) {
      if (clearInput) setTagInput('');
      setTagError(undefined);
      return;
    }
    const controller = new AbortController();
    tagRequest.current = controller;
    setSavingTags(true);
    setTagError(undefined);
    try {
      await onSaveMetadata({ metadataRevision, tags: next }, controller.signal);
      if (clearInput && !controller.signal.aborted) setTagInput('');
    } catch (cause) {
      if (!controller.signal.aborted) setTagError(cause instanceof ApiError && cause.status === 409
        ? t('test.theTagsOrTestInformationWere') : errorMessage(cause));
    } finally {
      tagRequest.current = null;
      if (!controller.signal.aborted) setSavingTags(false);
    }
  }

  function addTags(added: string[], clearInput = false) {
    void saveTags([...new Set([...tags, ...added])], clearInput);
  }

  return <div className="ds-detail overview-frame">
    <div className="overview-main">
      <section className="ds-panel overview-summary" aria-labelledby="version-description-title">
        <div className="ds-panel-head">
          <h2 id="version-description-title">{t('test.testStepsAndNotes')}</h2>
          {version ? <div className="overview-summary-actions">
            <div className="overview-release"><span>{t('test.publishedVersion')}</span><strong>{t('test.v', { revision: version.revision })}</strong></div>
            {onSaveMetadata && !loading && metadataRevision ? <button type="button" className="button quiet compact" aria-haspopup="dialog" disabled={savingTags}
              onClick={() => setNotes({ version, metadataRevision })}>{t('test.editNotesAndBackground')}</button> : null}
          </div> : null}
        </div>
        <div className="overview-description">
          {loading ? <Loading text={t('test.loadingTestInformation')} /> : version ? <>
            <VersionMarkdown text={version.description?.trim() || t('test.thisVersionHasNoNotes')} />
            {version.backgroundSummary?.trim() ? <details className="version-background"><summary>{t('test.versionBackgroundSummary')}</summary><p className="summary-content">{version.backgroundSummary}</p></details> : null}
          </> : published ? <Notice message={versionError ?? t('test.thePublishedVersionCannotBeLoaded')} retry={onRefreshVersion} retryLabel={t('test.refreshVersions')} />
            : <p className="muted">{test?.description?.trim() || (onSaveMetadata ? t('test.describeTheTestStepsAndExpected') : t('test.noTestNotesYet'))}</p>}
        </div>
        {version ? <div className="overview-release-meta">
          <p className="overview-release-time"><span>{t('test.published')}</span><time dateTime={version.createdAt}>{formatDate(version.createdAt)}</time></p>
          {onSaveMetadata && executionCapability?.available !== true ? <p id="formal-execution-reason" className="overview-execution-note"><AlertIcon /><span>{capabilityReason(executionCapability)}</span></p> : null}
        </div> : null}
      </section>
      {runHistory}
    </div>

    <aside className="overview-side" aria-label={t('test.tagsScriptAndVersions')}>
      <section className="ds-panel test-tags-section" aria-labelledby="test-tags-title">
        <div className="ds-panel-head"><h2 id="test-tags-title">{t('test.tags')}</h2></div>
        <div className="tag-editor">
          {tags.length ? <div className="tag-list" aria-label={t('test.currentTags')}>
            {tags.map((tag) => <span key={tag} className="tag-pill">
              <span>#{tag}</span>
              {onSaveMetadata ? <button type="button" className="tag-remove" aria-label={t('test.removeTag', { tag })} disabled={!canEditTags}
                onClick={() => { void saveTags(tags.filter((value) => value !== tag)); }}><CloseIcon /></button> : null}
            </span>)}
          </div> : onSaveMetadata ? null : <p className="muted">{t('test.noTagsYet')}</p>}
          {onSaveMetadata ? <>
          <form className="tag-form" onSubmit={(event) => { event.preventDefault(); addTags(parseTagInput(tagInput), true); }}>
            <input id="test-tag-input" type="text" className="text-input tag-input" value={tagInput} maxLength={32} disabled={!canEditTags || atLimit}
              placeholder={t('test.enterATag')} aria-label={t('test.newTag')} onChange={(event) => setTagInput(event.target.value)} />
            <button type="submit" className="button secondary" disabled={!canEditTags || atLimit || !parseTagInput(tagInput).length}><PlusIcon />{t('test.addTag')}</button>
          </form>
          {atLimit ? <p className="inline-hint">{t('test.eachTestCanHaveUpTo', { mAX_TEST_TAGS: MAX_TEST_TAGS })}</p> : null}
          {aiTags.length ? <div className="tag-suggestions" role="group" aria-label={t('test.tagsSuggestedByAi')}>
            <span className="muted">{t('test.aiSuggestions')}</span>
            {aiTags.map((tag) => <button key={tag} type="button" className="tag-suggestion" disabled={!canEditTags || atLimit}
              aria-label={t('test.useSuggestedTag', { tag })} onClick={() => addTags([tag])}><PlusIcon />#{tag}</button>)}
          </div> : null}
          {suggestions.length ? <div className="tag-suggestions" role="group" aria-label={t('test.commonTagsInThisWorkspace')}>
            {suggestions.map((tag) => <button key={tag} type="button" className="tag-suggestion" disabled={!canEditTags || atLimit}
              onClick={() => addTags([tag])}><PlusIcon />#{tag}</button>)}
          </div> : null}
          {savingTags ? <p className="inline-hint" role="status">{t('test.savingTags')}</p> : null}
          {tagError ? <><Notice message={tagError} /><a href="#test-tag-input">{t('test.checkTheTag')}</a></> : null}
          </> : null}
        </div>
      </section>
      {version ? <details className="published-script-section advanced-info"><summary>{t('common.moreDetails')}</summary>
        <div className="section-heading"><h2 id="published-script-title">{t('test.script')}</h2><span className="overview-readonly"><LockIcon />{t('test.readOnly')}</span></div>
        <p className="script-version-label">{t('test.writtenBy', { scriptOriginLabel: scriptOriginLabel(version.scriptOrigin) })}</p>
        <textarea className="overview-code" aria-label={t('test.publishedScriptReadOnly')} readOnly spellCheck={false} rows={8} value={version.script} />
      </details> : null}
      {versionHistory}
    </aside>
    {notes && onSaveMetadata ? <ScriptNotesDialog version={notes.version} metadataRevision={notes.metadataRevision} onSave={onSaveMetadata} onClose={() => setNotes(undefined)} /> : null}
  </div>;
}
