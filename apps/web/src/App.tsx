import { useCallback, useEffect, useRef, useState } from 'react';
import { DEFAULT_DEV_USER, DEV_IDENTITIES } from './access';
import { ApiError, errorMessage } from './api';
import { Loading, Notice } from './components';
import { DisplayPreferences } from './DisplayPreferences';
import { ArrowRightIcon, SlidersIcon } from './icons';
import { workspaceHref } from './navigation';
import { WorkspaceView } from './WorkspaceView';
import whippetIllustration from './assets/brand/login-art.webp';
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
  const confirmTestNavigation = useCallback(() => !draftDirty.current || window.confirm('有未儲存的腳本修改或尚未送達的操作。確定離開？未儲存的內容會遺失；AI 任務與已送出的請求會在背景繼續。'), []);
  const confirmNavigation = useCallback(() => (!draftDirty.current && !settingsDirty.current) || window.confirm('有未儲存的腳本修改、帳密或尚未送達的操作。確定離開？未儲存的內容會遺失；AI 任務與已送出的請求會在背景繼續。'), []);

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
      setLoginError(error instanceof ApiError && error.status === 401 ? '請確認管理金鑰後再登入。' : errorMessage(error));
    }
    finally { api.setAdminToken(''); setLoggingIn(false); loginLock.current = false; }
  }

  const sessionChanged = useCallback(() => {
    forgetLocation();
    setUser(null);
    setIdentity(DEFAULT_DEV_USER);
    setLoginError('登入身分已變更或過期。請重新選擇開發身分登入。');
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
    catch (error) { setLoginError(`登出請求未確認：${errorMessage(error)} 請關閉此分頁並確認 Server session 已失效。`); }
    finally { setLoggingOut(false); }
  }

  return (
    <>
      <a className="skip-link" href="#main">跳至主要內容</a>
      {user === undefined ? <main id="main" tabIndex={-1}><Loading text="正在確認登入狀態…" /></main> : !user ? (
        <main id="main" className="login-layout">
          <button type="button" className="ds-prefs-button" popoverTarget="login-preferences"><SlidersIcon />顯示設定</button>
          <div id="login-preferences" className="ds-prefs" role="group" aria-label="顯示設定" popover="auto"><DisplayPreferences /></div>
          <section className="login-brand ds-art" aria-hidden="true">
            <img className="login-illustration" src={whippetIllustration} width={640} height={640} alt="" />
            <strong>Whippet</strong>
            <span>自動化測試工作台</span>
          </section>
          <section className="login-panel" aria-labelledby="login-title">
            <h1 id="login-title">登入 Whippet</h1>
            <p>用對話建立測試案例，核對測試步驟與驗證結果後，再確認發佈。</p>
            <form className="login-form" onSubmit={(event) => { event.preventDefault(); void login(); }}>
              <div className="settings-field">
                <label htmlFor="dev-identity">開發身分</label>
                <select id="dev-identity" className="text-input" value={identity} disabled={loggingIn || loggingOut} onChange={(event) => setIdentity(event.target.value)}>
                  {DEV_IDENTITIES.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
                </select>
              </div>
              <label className="settings-field">管理金鑰（環境要求時才需填寫）
                <input className="text-input" id="login-key" type="password" aria-describedby={loginError ? "login-error" : undefined} value={adminKeyInput} onChange={(event) => setAdminKeyInput(event.target.value)} autoComplete="off" spellCheck={false} disabled={loggingIn || loggingOut} />
              </label>
              <button type="submit" className="button primary login-button" disabled={loggingIn || loggingOut}>
                {loggingOut ? '登出中…' : loggingIn ? '登入中…' : '登入'}<ArrowRightIcon />
              </button>
            </form>
            {loginError ? <div id="login-error"><Notice message={loginError} /><a href="#login-key">檢查管理金鑰</a> · <a href="#dev-identity">檢查開發身分</a></div> : null}
            <p className="fine-print">開發身分供開發與驗收使用。</p>
          </section>
        </main>
      ) : <WorkspaceView key={user.id} api={api} apiBase={apiBase} user={user} onUserUpdated={updateUser} onSessionChanged={sessionChanged}
        onLogout={() => { void logout(); }} onDirtyChange={onDirtyChange} confirmNavigation={confirmNavigation} onSettingsDirtyChange={onSettingsDirtyChange} confirmTestNavigation={confirmTestNavigation} />}
    </>
  );
}
