import { CheckCircle2, AlertCircle, X } from 'lucide-react';

export interface ToastMsg {
  id: number;
  tone: 'success' | 'error';
  text: string;
}

export function ToastStack({
  toasts,
  onDismiss,
}: {
  toasts: ToastMsg[];
  onDismiss: (id: number) => void;
}) {
  if (toasts.length === 0) return null;
  return (
    <div
      style={{
        position: 'fixed',
        bottom: 20,
        right: 20,
        zIndex: 90,
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
        maxWidth: 380,
      }}
    >
      {toasts.map((t) => (
        <div
          key={t.id}
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            padding: '10px 14px',
            borderRadius: 10,
            background: 'var(--gp-rail-bg)',
            color: '#fff',
            boxShadow: 'var(--gp-shadow-md)',
            fontSize: 13,
            fontWeight: 500,
          }}
        >
          {t.tone === 'success' ? (
            <CheckCircle2 size={16} color="#2dd4bf" />
          ) : (
            <AlertCircle size={16} color="#fb7185" />
          )}
          <span style={{ flex: 1 }}>{t.text}</span>
          <button
            onClick={() => onDismiss(t.id)}
            style={{
              background: 'transparent',
              border: 'none',
              color: '#9ca3af',
              cursor: 'pointer',
              padding: 2,
              display: 'flex',
            }}
          >
            <X size={14} />
          </button>
        </div>
      ))}
    </div>
  );
}
