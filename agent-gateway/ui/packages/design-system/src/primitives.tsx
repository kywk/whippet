import { useId } from 'react';
import type { ButtonHTMLAttributes, ReactNode } from 'react';

export function Button({
  children, variant = 'secondary', compact = false, className = '', type = 'button', ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: 'primary' | 'secondary' | 'quiet' | 'danger-outline';
  compact?: boolean;
}) {
  return <button {...props} type={type} className={`button ${variant}${compact ? ' compact' : ''}${className ? ` ${className}` : ''}`}>{children}</button>;
}

export type BadgeTone = 'neutral' | 'active' | 'success' | 'danger';

export function StatusBadge({ children, tone = 'neutral', dot = true }: {
  children: ReactNode; tone?: BadgeTone; dot?: boolean;
}) {
  return <span className={`status-badge ${tone}`}>{dot ? <span className="status-dot" aria-hidden="true" /> : null}{children}</span>;
}

export function Notice({ message, retry, retryLabel = '重試' }: {
  message: string; retry?: () => void; retryLabel?: string;
}) {
  return <div className="notice" role="alert"><p>{message}</p>{retry ? <Button compact onClick={retry}>{retryLabel}</Button> : null}</div>;
}

export function Loading({ text }: { text: string }) {
  return <div className="loading-state" role="status">
    <p>{text}</p><div className="loading-line" aria-hidden="true" /><div className="loading-line short" aria-hidden="true" />
  </div>;
}

export function EmptyState({ title, text, action, icon, heading: Heading = 'h2', className }: {
  title: string; text?: string; action?: ReactNode; icon?: ReactNode; heading?: 'h2' | 'h3'; className?: string;
}) {
  return <div className={className ? `empty-state ${className}` : 'empty-state'}>
    {icon}<Heading>{title}</Heading>{text ? <p>{text}</p> : null}{action}
  </div>;
}

interface FieldControlProps {
  id: string;
  className: string;
  required: boolean;
  'aria-describedby'?: string;
  'aria-invalid'?: true;
}

export function Field({ label, hint, error, required = false, children }: {
  label: string; hint?: string; error?: string; required?: boolean;
  children: (controlProps: FieldControlProps) => ReactNode;
}) {
  const id = useId();
  const description = [hint ? `${id}-hint` : null, error ? `${id}-error` : null].filter(Boolean).join(' ');
  return <div className="ag-field">
    <label htmlFor={id}>{label}{required ? <span aria-hidden="true"> *</span> : null}</label>
    {hint ? <p id={`${id}-hint`} className="ag-hint">{hint}</p> : null}
    {children({ id, className: 'ag-input', required, 'aria-describedby': description || undefined, 'aria-invalid': error ? true : undefined })}
    {error ? <p id={`${id}-error`} className="ag-field-error" role="alert">{error}</p> : null}
  </div>;
}

export function DataTable({ caption, children, className }: { caption: string; children: ReactNode; className?: string }) {
  const captionId = useId();
  return <div className={className ? `table-scroll ${className}` : 'table-scroll'} role="region" aria-labelledby={captionId} tabIndex={0}>
    <table className="ag-table"><caption id={captionId} className="ag-sr-only">{caption}</caption>{children}</table>
  </div>;
}
