import { t, useLocale } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { DEFAULT_DEV_USER, DEV_IDENTITIES } from './access';
import { ApiError, errorMessage } from './api';
import { Loading, Notice } from './components';
import { DisplayPreferences, LocaleNotice } from './DisplayPreferences';
import { ArrowRightIcon, SlidersIcon } from './icons';
import { workspaceHref } from './navigation';
import { WorkspaceView } from './WorkspaceView';
import whippetIllustration from './assets/brand/hero.webp';
import type { DevUser, WhippetApi } from './types';

export interface AppProps {
  api: WhippetApi;
  apiBase: string;
}

export interface EditingGuard {
  onDirtyChange: (dirty: boolean) => void;
  confirmNavigation: () => boolean;
}

/** 清除目前位置，避免下一個登入身分沿用上一位的畫面。 */
function forgetLocation() {
  history.replaceState({ ...history.state, whippet: undefined }, '', workspaceHref(location.pathname, location.search));
}

/** 登入狀態與離開前的確認。登入後的畫面由 WorkspaceView 負責。 */
export function App({ api, apiBase }: AppProps) {
  useLocale();
  const [user, setUser] = useState<DevUser | null>();
  const [identity, setIdentity] = useState<string>(DEFAULT_DEV_USER);
  const [loggingIn, setLoggingIn] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [loginError, setLoginError] = useState<string>();
  const [adminKeyInput, setAdminKeyInput] = useState('');
  const loginLock = useRef(false);
  const draftDirty = useRef(false);
  const settingsDirty = useRef(false);
  const onDirtyChange = useCallback((dirty: boolean) => { draftDirty.current = dirty; }, []);
  const onSettingsDirtyChange = useCallback((dirty: boolean) => { settingsDirty.current = dirty; }, []);
  // AI 任務在背景進行，離開不需要確認；只有「真的會遺失的內容」才詢問：
  // 未儲存的手動腳本、尚未送達的請求、未保存的帳密。未送出的訊息會自動保留為草稿。
  const confirmTestNavigation = useCallback(() => !draftDirty.current || window.confirm(t('shell.youHaveUnsavedScriptChangesOr')), []);
  const confirmNavigation = useCallback(() => (!draftDirty.current && !settingsDirty.current) || window.confirm(t('shell.youHaveUnsavedScriptChangesCredentials')), []);

  useEffect(() => {
    const controller = new AbortController();
    void api.getMe(controller.signal).then((current) => {
      if (!controller.signal.aborted) setUser(current);
    }, (cause) => {
      if (controller.signal.aborted) return;
      setUser(null);
      if (!(cause instanceof ApiError && cause.status === 401)) setLoginError(errorMessage(cause));
    });
    return () => controller.abort();
  }, [api]);

  async function login() {
    if (loginLock.current) return;
    loginLock.current = true;
    setLoggingIn(true);
    setLoginError(undefined);
    api.setAdminToken(adminKeyInput);
    try { setUser(await api.login(identity)); setAdminKeyInput(''); }
    catch (error) {
      setLoginError(error instanceof ApiError && error.status === 401 ? t('shell.checkTheAdminKeyThenSign') : errorMessage(error));
    }
    finally { api.setAdminToken(''); setLoggingIn(false); loginLock.current = false; }
  }

  const sessionChanged = useCallback(() => {
    forgetLocation();
    setUser(null);
    setIdentity(DEFAULT_DEV_USER);
    setLoginError(t('shell.yourSignInChangedOrExpired'));
  }, []);
  const updateUser = useCallback((current: DevUser) => {
    setUser((previous) => previous?.id === current.id ? current : previous);
  }, []);

  async function logout() {
    if (!confirmNavigation()) return;
    forgetLocation();
    setUser(null);
    setIdentity(DEFAULT_DEV_USER);
    setAdminKeyInput('');
    api.setAdminToken('');
    setLoginError(undefined);
    setLoggingOut(true);
    try { await api.logout(); }
    catch (error) { setLoginError(t('shell.signOutWasNotConfirmedClose', { errorMessage: errorMessage(error) })); }
    finally { setLoggingOut(false); }
  }

  return (
    <>
      <a className="skip-link" href="#main">{t('shell.skipToMainContent')}</a>
      <LocaleNotice />
      {user === undefined ? <main id="main" tabIndex={-1}><Loading text={t('shell.checkingSignIn')} /></main> : !user ? (
        <main id="main" className="login-layout">
          <button type="button" className="ds-prefs-button" popoverTarget="login-preferences"><SlidersIcon />{t('shell.display')}</button>
          <div id="login-preferences" className="ds-prefs" role="group" aria-label={t('shell.display')} popover="auto"><DisplayPreferences /></div>
          <section className="login-brand ds-art" aria-hidden="true">
            <img className="login-illustration" src={whippetIllustration} width={1280} height={720} alt="" />
            <strong>Whippet</strong>
            <span>{t('shell.automatedTestingWorkbench')}</span>
          </section>
          <section className="login-panel" aria-labelledby="login-title">
            <h1 id="login-title">{t('shell.signInToWhippet')}</h1>
            <p>{t('shell.createTestCasesInAConversation')}</p>
            <form className="login-form" onSubmit={(event) => { event.preventDefault(); void login(); }}>
              <div className="settings-field">
                <label htmlFor="dev-identity">{t('shell.developmentIdentity')}</label>
                <select id="dev-identity" className="text-input" value={identity} disabled={loggingIn || loggingOut} onChange={(event) => setIdentity(event.target.value)}>
                  {DEV_IDENTITIES.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
                </select>
              </div>
              <label className="settings-field">{t('shell.adminKeyOnlyIfThisEnvironment')}
                <input className="text-input" id="login-key" type="password" aria-describedby={loginError ? "login-error" : undefined} value={adminKeyInput} onChange={(event) => setAdminKeyInput(event.target.value)} autoComplete="off" spellCheck={false} disabled={loggingIn || loggingOut} />
              </label>
              <button type="submit" className="button primary login-button" disabled={loggingIn || loggingOut}>
                {loggingOut ? t('shell.signingOut') : loggingIn ? t('shell.signingIn') : t('shell.signIn')}<ArrowRightIcon />
              </button>
            </form>
            {loginError ? <div id="login-error"><Notice message={loginError} /><a href="#login-key">{t('shell.checkTheAdminKey')}</a> · <a href="#dev-identity">{t('shell.checkTheDevelopmentIdentity')}</a></div> : null}
            <p className="fine-print">{t('shell.developmentIdentitiesAreForDevelopmentAnd')}</p>
          </section>
        </main>
      ) : <WorkspaceView key={user.id} api={api} apiBase={apiBase} user={user} onUserUpdated={updateUser} onSessionChanged={sessionChanged}
        onLogout={() => { void logout(); }} onDirtyChange={onDirtyChange} confirmNavigation={confirmNavigation} onSettingsDirtyChange={onSettingsDirtyChange} confirmTestNavigation={confirmTestNavigation} />}
    </>
  );
}
