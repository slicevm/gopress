import { CheckCircle2, LayoutTemplate, Palette } from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { ThemeItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { SiteEditorView } from './SiteEditorView';

export function AppearanceView({
  shortcodes = [],
  onToast,
  onRefreshBoot,
}: {
  shortcodes?: string[];
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [themes, setThemes] = useState<ThemeItem[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [missingShots, setMissingShots] = useState<Record<string, boolean>>({});
  const [tab, setTab] = useState<'themes' | 'site-editor'>('themes');

  async function load() {
    try {
      const list = await api.listThemes();
      setThemes(list || []);
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  useEffect(() => {
    load();
  }, []);

  async function activate(th: ThemeItem) {
    setBusy(th.slug);
    try {
      await api.activateTheme(th.slug, th.parent || th.slug);
      onToast('success', `Activated theme "${th.name}"`);
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setBusy(null);
    }
  }

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">{tab === 'themes' ? 'Themes' : 'Visual Site Editor (FSE)'}</h1>
          <p className="gp-page-subtitle">
            {tab === 'themes'
              ? 'Transpiled WordPress themes & native Go FSE Block Themes with full template hierarchy parity.'
              : 'Edit block templates, template parts, and theme.json Global Styles with live server-rendered preview.'}
          </p>
        </div>
        <div className="gp-seg">
          <button
            type="button"
            className={`gp-seg-btn ${tab === 'themes' ? 'active' : ''}`}
            onClick={() => setTab('themes')}
          >
            <Palette size={13} /> Themes
          </button>
          <button
            type="button"
            className={`gp-seg-btn ${tab === 'site-editor' ? 'active' : ''}`}
            onClick={() => setTab('site-editor')}
          >
            <LayoutTemplate size={13} /> Site Editor (FSE)
          </button>
        </div>
      </div>

      {tab === 'site-editor' ? (
        <SiteEditorView shortcodes={shortcodes} onToast={onToast} onRefreshBoot={onRefreshBoot} />
      ) : (
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fill, minmax(290px, 1fr))',
          gap: 16,
        }}
      >
        {themes.map((th) => (
            <div
              key={th.slug}
              style={{
                background: 'var(--gp-surface)',
                border: th.active ? '2px solid var(--gp-primary)' : '1px solid var(--gp-border)',
                borderRadius: 'var(--gp-radius-md)',
                overflow: 'hidden',
                boxShadow: 'var(--gp-shadow-xs)',
                display: 'flex',
                flexDirection: 'column',
              }}
            >
              <div
                style={{
                  height: 150,
                  background: th.active
                    ? 'linear-gradient(135deg, #d1e4dd 0%, #3858e9 100%)'
                    : 'linear-gradient(135deg, var(--gp-surface-subtle) 0%, var(--gp-border) 100%)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  color: th.active ? '#fff' : 'var(--gp-text-muted)',
                  overflow: 'hidden',
                }}
              >
                {th.screenshot && !missingShots[th.slug] ? (
                  <img
                    src={th.screenshot}
                    alt={`${th.name} screenshot`}
                    onError={() => setMissingShots((prev) => ({ ...prev, [th.slug]: true }))}
                    style={{ width: '100%', height: '100%', objectFit: 'contain', objectPosition: 'center', background: 'var(--gp-surface-subtle)', display: 'block' }}
                  />
                ) : (
                  <Palette size={34} />
                )}
              </div>
              <div style={{ padding: 16, display: 'flex', flexDirection: 'column', flex: 1 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <strong style={{ fontSize: 15 }}>{th.name}</strong>
                  {th.active && (
                    <Badge tone="success">
                      <CheckCircle2 size={11} /> Active
                    </Badge>
                  )}
                </div>
                <div className="gp-mono" style={{ fontSize: 12, color: 'var(--gp-text-muted)', marginTop: 5 }}>
                  slug: {th.slug}
                  {th.parent && th.parent !== th.slug ? ` (child of ${th.parent})` : ''}
                </div>
                <div style={{ marginTop: 'auto', paddingTop: 14 }}>
                  {th.active ? (
                    <a href="/" target="_blank" rel="noreferrer">
                      <Button size="sm" variant="secondary">
                        Open Live Preview
                      </Button>
                    </a>
                  ) : (
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={busy === th.slug}
                      onClick={() => activate(th)}
                    >
                      {busy === th.slug ? 'Switching...' : 'Activate Theme'}
                    </Button>
                  )}
                </div>
              </div>
            </div>
        ))}
      </div>
      )}
    </div>
  );
}
