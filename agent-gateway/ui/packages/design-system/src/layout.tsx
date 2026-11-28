import { useId } from 'react';
import type { ReactNode } from 'react';

export function AppFrame({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={className ? `ag-frame ${className}` : 'ag-frame'}>{children}</div>;
}

export function ConsoleShell({ brand, navigation, identity, children, className, navigationLabel = '主要導覽' }: {
  brand: ReactNode; navigation: ReactNode; identity?: ReactNode; children: ReactNode; className?: string; navigationLabel?: string;
}) {
  const mainId = useId();
  return <AppFrame className={`ag-ui ag-console${className ? ` ${className}` : ''}`}>
    <a className="ag-skip-link" href={`#${mainId}`} onClick={(event) => {
      // Hash-based hosts retain their route when the skip link moves focus.
      event.preventDefault();
      document.getElementById(mainId)?.focus();
    }}>跳到主要內容</a>
    <div className="ag-console-rail">
      <div className="ag-console-brand">{brand}</div>
      <nav aria-label={navigationLabel} className="ag-console-nav">{navigation}</nav>
      {identity ? <div className="ag-console-identity">{identity}</div> : null}
    </div>
    <main id={mainId} className="ag-console-main" tabIndex={-1}><div className="ag-console-content">{children}</div></main>
  </AppFrame>;
}

export function PageHeader({ title, description, actions }: {
  title: string; description?: string; actions?: ReactNode;
}) {
  return <header className="ag-page-header">
    <div><h1>{title}</h1>{description ? <p>{description}</p> : null}</div>
    {actions ? <div className="ag-actions">{actions}</div> : null}
  </header>;
}
