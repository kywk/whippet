import type { KeyboardEvent } from 'react';

/** 分頁列的方向鍵、Home 與 End。activate 為 false 時只移動焦點，由 Enter 或空白鍵開啟。 */
export function moveTab(event: KeyboardEvent<HTMLElement>, activate = true) {
  const tabs = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]:not(:disabled)')];
  const index = tabs.findIndex((tab) => tab === event.target);
  if (index < 0) return;
  const next = event.key === 'ArrowRight' ? (index + 1) % tabs.length
    : event.key === 'ArrowLeft' ? (index + tabs.length - 1) % tabs.length
      : event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : undefined;
  if (next === undefined) return;
  event.preventDefault();
  tabs[next].focus();
  if (activate) tabs[next].click();
}
