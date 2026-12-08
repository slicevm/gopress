import type { ReactNode } from 'react';

export type BadgeTone = 'neutral' | 'success' | 'warning' | 'danger' | 'info' | 'purple';

const tones: Record<BadgeTone, { bg: string; color: string }> = {
  neutral: { bg: 'var(--gp-surface-hover)', color: 'var(--gp-text-secondary)' },
  success: { bg: 'var(--gp-success-bg)', color: 'var(--gp-success-text)' },
  warning: { bg: 'var(--gp-warning-bg)', color: 'var(--gp-warning-text)' },
  danger: { bg: 'var(--gp-danger-bg)', color: 'var(--gp-danger-text)' },
  info: { bg: 'var(--gp-info-bg)', color: 'var(--gp-info-text)' },
  purple: { bg: 'var(--gp-purple-bg)', color: 'var(--gp-purple-text)' },
};

export function Badge({ tone = 'neutral', children }: { tone?: BadgeTone; children: ReactNode }) {
  const t = tones[tone];
  return (
    <span
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 4,
        padding: '2px 9px',
        borderRadius: 'var(--gp-radius-pill)',
        fontSize: 11.5,
        fontWeight: 600,
        background: t.bg,
        color: t.color,
        whiteSpace: 'nowrap',
      }}
    >
      {children}
    </span>
  );
}
