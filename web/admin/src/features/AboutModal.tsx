import { Check, Copy, Cpu, Info, Layers, ShieldCheck, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { BootstrapData } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';

export function AboutModal({
  boot,
  onClose,
  onToast,
}: {
  boot: BootstrapData;
  onClose: () => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
}) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') onClose();
    }
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const v = boot.version;
  const tag = v?.tag || 'v0.1.0';
  const commit = v?.commit || 'dev';
  const buildDate = v?.build_date || 'dev';
  const goVersion = v?.go_version || 'Go';
  const platform = v?.platform || 'unknown';

  async function handleCopyDiagnostics() {
    const text = [
      `GoPress: ${tag} (commit ${commit}, built ${buildDate})`,
      `Runtime: ${goVersion} (${platform})`,
      `Theme: ${boot.active_theme || 'unknown'}`,
      `Active Plugins: ${boot.active_plugins.length}`,
      `Shortcodes: ${boot.shortcodes.length}`,
      `REST Namespaces: ${boot.rest_namespaces.length}`,
    ].join('\n');
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      onToast('success', 'Copied GoPress version & system diagnostics');
      setTimeout(() => setCopied(false), 1800);
    } catch {
      onToast('error', 'Clipboard copy blocked by browser');
    }
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="About GoPress"
      onClick={onClose}
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 1000,
        background: 'rgba(15, 23, 42, 0.55)',
        backdropFilter: 'blur(3px)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: 16,
      }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: '100%',
          maxWidth: 460,
          borderRadius: 14,
          background: 'var(--gp-surface)',
          border: '1px solid var(--gp-border)',
          boxShadow: '0 24px 60px rgba(0,0,0,0.32)',
          overflow: 'hidden',
        }}
      >
        <div
          style={{
            padding: '16px 18px',
            borderBottom: '1px solid var(--gp-border)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 12,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
            <div
              style={{
                width: 36,
                height: 36,
                borderRadius: 10,
                background: 'linear-gradient(135deg, #3858e9, #7c3aed)',
                color: '#fff',
                fontWeight: 800,
                fontSize: 14,
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              GP
            </div>
            <div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <span style={{ fontWeight: 700, fontSize: 15 }}>About GoPress</span>
                <Badge tone="info">{tag}</Badge>
              </div>
              <div style={{ fontSize: 12, color: 'var(--gp-text-muted)' }}>
                WordPress Core in Go + Zero-Trust SliceVM MicroVMs
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close About GoPress dialog"
            style={{
              width: 28,
              height: 28,
              borderRadius: 7,
              border: '1px solid var(--gp-border)',
              background: 'var(--gp-surface-subtle)',
              color: 'var(--gp-text-secondary)',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <X size={14} />
          </button>
        </div>

        <div style={{ padding: 18, display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: '1fr 1fr',
              gap: 10,
            }}
          >
            <div
              style={{
                padding: '10px 12px',
                borderRadius: 9,
                border: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
              }}
            >
              <div style={{ fontSize: 11, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                <Info size={11} /> Release Version
              </div>
              <div className="gp-mono" style={{ fontSize: 13.5, fontWeight: 700, marginTop: 3 }}>
                {tag}
              </div>
              <div className="gp-mono" style={{ fontSize: 10.5, color: 'var(--gp-text-muted)', marginTop: 2 }}>
                commit {commit}
              </div>
            </div>

            <div
              style={{
                padding: '10px 12px',
                borderRadius: 9,
                border: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
              }}
            >
              <div style={{ fontSize: 11, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                <Cpu size={11} /> Runtime Engine
              </div>
              <div className="gp-mono" style={{ fontSize: 13.5, fontWeight: 700, marginTop: 3 }}>
                {goVersion}
              </div>
              <div className="gp-mono" style={{ fontSize: 10.5, color: 'var(--gp-text-muted)', marginTop: 2 }}>
                {platform}
              </div>
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 9,
              border: '1px solid var(--gp-border)',
              background: 'var(--gp-surface-subtle)',
              fontSize: 12,
              display: 'flex',
              flexDirection: 'column',
              gap: 6,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span style={{ color: 'var(--gp-text-muted)', display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                <Layers size={12} /> Active Theme
              </span>
              <span className="gp-mono" style={{ fontWeight: 600 }}>{boot.active_theme || '—'}</span>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span style={{ color: 'var(--gp-text-muted)', display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                <ShieldCheck size={12} /> Active Plugins / Shortcodes
              </span>
              <span className="gp-mono" style={{ fontWeight: 600 }}>
                {boot.active_plugins.length} plugins · {boot.shortcodes.length} shortcodes
              </span>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span style={{ color: 'var(--gp-text-muted)' }}>Build Timestamp</span>
              <span className="gp-mono" style={{ fontSize: 11 }}>{buildDate}</span>
            </div>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <Button
              size="sm"
              variant="secondary"
              icon={copied ? <Check size={13} /> : <Copy size={13} />}
              onClick={handleCopyDiagnostics}
            >
              {copied ? 'Copied' : 'Copy Diagnostics'}
            </Button>
            <Button size="sm" variant="primary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
