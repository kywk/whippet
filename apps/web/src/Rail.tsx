import { t } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { KeyboardEvent, ReactNode, RefObject } from 'react';
import { siteRoleNames } from './access';
import { DisplayPreferences } from './DisplayPreferences';
import { ChevronDownIcon, CloseIcon, LogOutIcon, MenuIcon, SidebarIcon } from './icons';
import whippetIcon from './assets/brand/mark.svg';
import type { DevUser } from './types';

const preference = 'whippet.railCollapsed.v1';
export type Rail = ReturnType<typeof useRailDrawer>;

export function useRailDrawer() {
  const [medium] = useState(() => matchMedia('(max-width: 1279px)'));
  const [automatic, setAutomatic] = useState(medium.matches);
  const [saved, setSaved] = useState(() => {
    try { return localStorage.getItem(preference); } catch { return null; }
  });
  const collapsed = saved === null ? automatic : saved === '1';
  useEffect(() => {
    const update = () => setAutomatic(medium.matches);
    medium.addEventListener('change', update);
    return () => medium.removeEventListener('change', update);
  }, [medium]);

  function toggle() {
    const next = collapsed ? '0' : '1';
    setSaved(next);
    try { localStorage.setItem(preference, next); } catch { /* Session only. */ }
  }

  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const dismiss = useRef<HTMLButtonElement>(null);
  const tools = useRef<HTMLDivElement>(null);
  const close = useCallback(() => {
    tools.current?.hidePopover();
    setOpen(false);
  }, []);

  useEffect(() => {
    const narrow = matchMedia('(max-width: 960px)');
    const dismissTools = () => tools.current?.hidePopover();
    narrow.addEventListener('change', dismissTools);
    return () => narrow.removeEventListener('change', dismissTools);
  }, []);

  useEffect(() => {
    if (!open) return;
    const narrow = window.matchMedia('(max-width: 960px)');
    const closeOnDesktop = (event: MediaQueryListEvent) => { if (!event.matches) close(); };
    dismiss.current?.focus();
    narrow.addEventListener('change', closeOnDesktop);
    return () => {
      narrow.removeEventListener('change', closeOnDesktop);
      if (narrow.matches) trigger.current?.focus();
    };
  }, [open, close]);

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (open && event.key === 'Escape' && !event.defaultPrevented && !tools.current?.matches(':popover-open')) {
      event.preventDefault();
      close();
    }
  }

  const shell = `app-shell${open ? ' rail-open' : ''}${collapsed ? ' rail-collapsed' : ''}`;
  return { shell, collapsed, toggle, open, trigger, dismiss, tools, show: useCallback(() => setOpen(true), []), close, onKeyDown };
}

export function RailBar({ rail, name, unread, onHome, children }: { rail: Rail; children?: ReactNode; name: string; unread?: number; onHome?: () => void }) {
  const label = rail.collapsed ? t('shell.expandSidebar') : t('shell.collapseSidebar');
  return <header className="rail-bar">
    <button type="button" className="rail-icon-button light rail-toggle" aria-label={label} title={label}
      aria-expanded={!rail.collapsed} aria-controls="app-rail" onClick={rail.toggle}><SidebarIcon collapsed={rail.collapsed} /></button>
    <button type="button" ref={rail.trigger} className="button quiet compact drawer-trigger" aria-expanded={rail.open}
      aria-controls="app-rail" onClick={rail.show}><MenuIcon />{onHome ? t('shell.tests') : t('shell.menu')}</button>
    {onHome ? <button type="button" className="workspace-link" aria-label={name + t('shell.workspaceHome')} title={name} onClick={onHome}>{name}</button> : <span>{name}</span>}
    {unread ? <span className="unread-light inline" aria-label={unread + t('shell.new')} /> : null}
    {children}
  </header>;
}

export function RailHead({ name, rail, onHome, current, closeLabel = t('shell.closeMenu') }: { name: string; current?: boolean; closeLabel?: string; rail: Rail; onHome: () => void }) {
  const homeLabel = name === 'Whippet' ? t('shell.whippetWorkspaceHome') : t('shell.whippetWorkspaceHome2', { name });
  // Explicit tabIndex keeps home and the collapsed shortcuts in WebKit’s Tab order on macOS.
  return <div className="rail-head">
    <button type="button" className="rail-home" tabIndex={0} aria-current={current ? 'page' : undefined} aria-label={homeLabel} title={homeLabel} onClick={onHome}>
      <img className="rail-logo" src={whippetIcon} width={38} height={38} alt="" />
      <span>Whippet</span>
    </button>
    <button type="button" ref={rail.dismiss} className="rail-icon-button rail-mobile-close" aria-label={closeLabel} onClick={rail.close}><CloseIcon /></button>
  </div>;
}

export function RailTools({ user, onLogout, panel, children }: { user: DevUser; onLogout: () => void; panel: RefObject<HTMLDivElement | null>; children?: ReactNode }) {
  const trigger = useRef<HTMLButtonElement>(null);
  return <>
    <button type="button" className="rail-link rail-tools-trigger" ref={trigger} aria-label={t('shell.more')} popoverTarget="rail-tools"><ChevronDownIcon /><span>{t('shell.more')}</span></button>
    <div id="rail-tools" className="rail-tools-panel" role="group" aria-label={t('shell.more')} popover="auto" ref={panel}
      onToggle={event => {
        if (event.newState === 'open') {
          event.currentTarget.querySelector('button')?.focus();
        } else if (document.activeElement === document.body || event.currentTarget.contains(document.activeElement)) {
          trigger.current?.focus();
        }
      }}>
      {children}
      <div className="rail-tools-section" role="group" aria-label={t('shell.display')}><DisplayPreferences /></div>
      <div className="rail-tools-section rail-tools-account" role="group" aria-label={t('shell.account')}>
        <p className="rail-identity"><span className="sr-only">{t('shell.signedInAs')}</span>{user.name}{user.role !== 'none' && siteRoleNames[user.role] !== user.name ? ` · ${siteRoleNames[user.role]}` : ''}</p>
        <button type="button" className="rail-link" onClick={onLogout}><LogOutIcon />{t('shell.signOut')}</button>
      </div>
    </div>
  </>;
}
