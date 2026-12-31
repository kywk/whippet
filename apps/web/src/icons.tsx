import type { ReactNode } from 'react';

// 單一線寬（1.6）、20px 格線的自繪圖示；全站共用。
function Icon({ children }: { children: ReactNode }) {
  return <svg className="icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{children}</svg>;
}

export const PlusIcon = () => <Icon><path d="M10 4v12M4 10h12" /></Icon>;
export const SearchIcon = () => <Icon><circle cx="9" cy="9" r="5" /><path d="m13 13 3.5 3.5" /></Icon>;
export const FilterIcon = () => <Icon><path d="M3.5 5.5h13M6 10h8m-5.5 4.5h3" /></Icon>;
export const ChevronDownIcon = () => <Icon><path d="m5 8 5 5 5-5" /></Icon>;
export const ChevronRightIcon = () => <Icon><path d="m8 5 5 5-5 5" /></Icon>;
export const ArrowRightIcon = () => <Icon><path d="M4 10h12m-5-5 5 5-5 5" /></Icon>;
export const SendIcon = () => <Icon><path d="M10 16V4m-5 5 5-5 5 5" /></Icon>;
export const CheckIcon = () => <Icon><path d="m4.5 10.5 3.5 3.5 7.5-8" /></Icon>;
export const ClockIcon = () => <Icon><circle cx="10" cy="10" r="6.5" /><path d="M10 6v4l2.5 1.5" /></Icon>;
export const CloseIcon = () => <Icon><path d="m5 5 10 10M15 5 5 15" /></Icon>;
export const ScriptIcon = () => <Icon><path d="m7 6-4 4 4 4m6-8 4 4-4 4M11 4 9 16" /></Icon>;
export const ReportIcon = () => <Icon><path d="M5 3h7l3 3v11H5z" /><path d="M12 3v3h3M8 10h4M8 13h4" /></Icon>;
export const EyeIcon = () => <Icon><path d="M2 10s3-5.5 8-5.5S18 10 18 10s-3 5.5-8 5.5S2 10 2 10Z" /><circle cx="10" cy="10" r="2.2" /></Icon>;
export const BookIcon = () => <Icon><path d="M4 4.5A1.5 1.5 0 0 1 5.5 3H16v12H5.5A1.5 1.5 0 0 0 4 16.5z" /><path d="M4 16.5A1.5 1.5 0 0 0 5.5 18H16" /></Icon>;
export const ArchiveIcon = () => <Icon><rect x="3" y="4" width="14" height="4" rx="1" /><path d="M4.5 8v7.5A1.5 1.5 0 0 0 6 17h8a1.5 1.5 0 0 0 1.5-1.5V8M8 11h4" /></Icon>;
export const TrashIcon = () => <Icon><path d="M4 6h12M8 6V4h4v2m-6 0 .6 10h6.8L14 6" /></Icon>;
export const RefreshIcon = () => <Icon><path d="M16 10a6 6 0 1 1-1.8-4.3M16 3.5v3h-3" /></Icon>;
export const ExternalIcon = () => <Icon><path d="M11 4h5v5m0-5-8 8M8 4H4v12h12v-4" /></Icon>;
export const PlayIcon = () => <Icon><path d="M6 4.5v11l9-5.5z" /></Icon>;
export const MicIcon = () => <Icon><rect x="7.5" y="2.5" width="5" height="9" rx="2.5" /><path d="M4.5 9a5.5 5.5 0 0 0 11 0M10 14.5V18" /></Icon>;
export const BellIcon = () => <Icon><path d="M5 14V9a5 5 0 0 1 10 0v5l1.5 1.5h-13zM8.5 17.5h3" /></Icon>;
export const GearIcon = () => <Icon><circle cx="10" cy="10" r="2.5" /><path d="M10 2.5v2m0 11v2M2.5 10h2m11 0h2M4.7 4.7l1.4 1.4m7.8 7.8 1.4 1.4m0-10.6-1.4 1.4M6.1 13.9l-1.4 1.4" /></Icon>;
export const SlidersIcon = () => <Icon><path d="M3 6.5h7.5m4 0H17M3 13.5h2.5m4 0H17" /><circle cx="12.5" cy="6.5" r="2" /><circle cx="7.5" cy="13.5" r="2" /></Icon>;
export const AlertIcon = () => <Icon><path d="M10 3 2.5 16.5h15z" /><path d="M10 8v4m0 2.5v.01" /></Icon>;
export const LockIcon = () => <Icon><rect x="4.5" y="9" width="11" height="8" rx="1.5" /><path d="M7 9V6.5a3 3 0 0 1 6 0V9" /></Icon>;
export const UsersIcon = () => <Icon><circle cx="7.5" cy="6.5" r="2.5" /><path d="M2.5 16v-1a3.5 3.5 0 0 1 3.5-3.5h3a3.5 3.5 0 0 1 3.5 3.5v1m.5-11.9a2.5 2.5 0 0 1 0 4.8m1.5 2.6a3.5 3.5 0 0 1 3 3.5v1" /></Icon>;
export const LogOutIcon = () => <Icon><path d="M9 4H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h4m-1-6h9m-3.5-3.5L17 10l-3.5 3.5" /></Icon>;
export const PanelIcon = () => <Icon><rect x="3" y="4" width="14" height="12" rx="2" /><path d="M12.5 4v12" /></Icon>;
const sidebarPaths = {
  'panel-close': 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m6-12-3 3 3 3',
  'panel-open': 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m4-12 3 3-3 3',
};

export function SidebarIcon({ collapsed }: { collapsed: boolean }) {
  return (
    <svg aria-hidden="true" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.8" strokeLinejoin="round" strokeLinecap="round">
      <path d={sidebarPaths[collapsed ? 'panel-open' : 'panel-close']} />
    </svg>
  );
}
export const ExpandIcon = () => <Icon><path d="M12.5 3.5h4v4M16.5 3.5l-4.8 4.8M7.5 16.5h-4v-4M3.5 16.5l4.8-4.8" /></Icon>;
export const CollapseIcon = () => <Icon><path d="M16.5 8h-4.5V3.5M12 8l4.5-4.5M3.5 12H8v4.5M8 12l-4.5 4.5" /></Icon>;
export const MenuIcon = () => <Icon><path d="M3.5 6h13M3.5 10h13M3.5 14h13" /></Icon>;
