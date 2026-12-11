import { X } from 'lucide-react';
import { useEffect, type ReactNode } from 'react';

export function Drawer({
  open,
  title,
  subtitle,
  width = 640,
  onClose,
  headerActions,
  children,
}: {
  open: boolean;
  title: string;
  subtitle?: string;
  width?: number;
  onClose: () => void;
  headerActions?: ReactNode;
  children: ReactNode;
}) {
  useEffect(() => {
    if (!open) return;
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;
  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 60,
        display: 'flex',
        justifyContent: 'flex-end',
        background: 'rgba(15, 23, 42, 0.42)',
        backdropFilter: 'blur(2px)',
      }}
      onClick={onClose}
    >
      <aside
        style={{
          width: `min(${width}px, 94vw)`,
          height: '100vh',
          background: 'var(--gp-surface)',
          borderLeft: '1px solid var(--gp-border)',
          boxShadow: 'var(--gp-shadow-lg)',
          display: 'flex',
          flexDirection: 'column',
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <header
          style={{
            padding: '15px 20px',
            borderBottom: '1px solid var(--gp-border)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 12,
          }}
        >
          <div style={{ minWidth: 0 }}>
            <h2
              style={{
                margin: 0,
                fontSize: 16,
                fontWeight: 700,
                color: 'var(--gp-text)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {title}
            </h2>
            {subtitle && (
              <div style={{ fontSize: 12, color: 'var(--gp-text-muted)', marginTop: 2 }}>
                {subtitle}
              </div>
            )}
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            {headerActions}
            <button
              onClick={onClose}
              aria-label="Close drawer"
              style={{
                width: 32,
                height: 32,
                borderRadius: 8,
                border: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
                cursor: 'pointer',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              <X size={16} />
            </button>
          </div>
        </header>
        <div style={{ flex: 1, overflowY: 'auto', padding: 20 }}>{children}</div>
      </aside>
    </div>
  );
}
