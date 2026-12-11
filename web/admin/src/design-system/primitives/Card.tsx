import type { CSSProperties, ReactNode } from 'react';

export function Card({
  title,
  subtitle,
  actions,
  children,
  style,
  padding = 18,
}: {
  title?: string;
  subtitle?: string;
  actions?: ReactNode;
  children: ReactNode;
  style?: CSSProperties;
  padding?: number;
}) {
  return (
    <section
      style={{
        background: 'var(--gp-surface)',
        border: '1px solid var(--gp-border)',
        borderRadius: 'var(--gp-radius-md)',
        boxShadow: 'var(--gp-shadow-xs)',
        overflow: 'hidden',
        display: 'flex',
        flexDirection: 'column',
        ...style,
      }}
    >
      {(title || actions) && (
        <header
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 12,
            padding: '13px 18px',
            borderBottom: '1px solid var(--gp-border)',
          }}
        >
          <div>
            {title && (
              <h3 style={{ margin: 0, fontSize: 14.5, fontWeight: 700, color: 'var(--gp-text)' }}>
                {title}
              </h3>
            )}
            {subtitle && (
              <p style={{ margin: '2px 0 0', fontSize: 12, color: 'var(--gp-text-muted)' }}>
                {subtitle}
              </p>
            )}
          </div>
          {actions}
        </header>
      )}
      <div style={{ padding, flex: 1 }}>{children}</div>
    </section>
  );
}
