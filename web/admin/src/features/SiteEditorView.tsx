import {
  LayoutTemplate,
  Monitor,
  Paintbrush,
  RefreshCw,
  RotateCcw,
  Save,
  Smartphone,
  Tablet,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { FSEState, FSETemplateItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { GutenbergBlockEditor } from './GutenbergBlockEditor';

export function SiteEditorView({
  shortcodes = [],
  onToast,
  onRefreshBoot,
}: {
  shortcodes?: string[];
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [state, setState] = useState<FSEState | null>(null);
  const [loading, setLoading] = useState(true);
  const [railTab, setRailTab] = useState<'templates' | 'parts' | 'styles'>('templates');
  const [selected, setSelected] = useState<FSETemplateItem | null>(null);
  const [draftContent, setDraftContent] = useState('');
  const [saving, setSaving] = useState(false);

  // Global styles editor state (color & typography overrides stored in wp_global_styles)
  const [bgColor, setBgColor] = useState('#ffffff');
  const [textColor, setTextColor] = useState('#111827');
  const [linkColor, setLinkColor] = useState('#3858e9');
  const [fontSize, setFontSize] = useState('16px');
  const [contentSize, setContentSize] = useState('840px');

  // Live preview iframe state
  const [previewHtml, setPreviewHtml] = useState('');
  const [previewBusy, setPreviewBusy] = useState(false);
  const [viewport, setViewport] = useState<'desktop' | 'tablet' | 'mobile'>('desktop');

  async function loadState(preserveSlug?: string) {
    setLoading(true);
    try {
      const data = await api.getFSEState();
      setState(data);
      const gs = (data.global_styles || {}) as Record<string, any>;
      const styles = (gs.styles || {}) as Record<string, any>;
      const settings = (gs.settings || {}) as Record<string, any>;
      if (styles.color?.background) setBgColor(String(styles.color.background));
      if (styles.color?.text) setTextColor(String(styles.color.text));
      if (styles.elements?.link?.color?.text) setLinkColor(String(styles.elements.link.color.text));
      if (styles.typography?.fontSize) setFontSize(String(styles.typography.fontSize));
      if (settings.layout?.contentSize) setContentSize(String(settings.layout.contentSize));

      const all = [...(data.templates || []), ...(data.parts || [])];
      const nextSel =
        (preserveSlug ? all.find((t) => t.slug === preserveSlug) : null) ||
        data.templates?.[0] ||
        data.parts?.[0] ||
        null;
      if (nextSel) {
        setSelected(nextSel);
        setDraftContent(nextSel.content);
      }
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    loadState();
  }, []);

  function buildGlobalStylesPayload() {
    return {
      version: 3,
      settings: {
        layout: { contentSize },
      },
      styles: {
        color: {
          background: bgColor,
          text: textColor,
        },
        typography: {
          fontSize,
        },
        elements: {
          link: {
            color: { text: linkColor },
          },
        },
      },
    };
  }

  async function refreshPreview(markup: string) {
    setPreviewBusy(true);
    try {
      const res = await api.previewFSE(markup, buildGlobalStylesPayload());
      setPreviewHtml(res.html || '');
    } catch {
      // keep previous preview
    } finally {
      setPreviewBusy(false);
    }
  }

  useEffect(() => {
    if (!selected) return;
    const t = setTimeout(() => {
      refreshPreview(draftContent);
    }, 260);
    return () => clearTimeout(t);
  }, [draftContent, selected?.slug, bgColor, textColor, linkColor, fontSize, contentSize]);

  async function handleSaveTemplate() {
    if (!selected) return;
    setSaving(true);
    try {
      await api.saveFSETemplate({
        slug: selected.slug,
        kind: selected.kind,
        title: selected.title,
        content: draftContent,
      });
      onToast('success', `Saved ${selected.kind} "${selected.slug}" & purged Edge Cache`);
      await loadState(selected.slug);
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function handleResetTemplate() {
    if (!selected) return;
    setSaving(true);
    try {
      await api.resetFSETemplate(selected.slug, selected.kind);
      onToast('success', `Reset "${selected.slug}" back to theme default`);
      await loadState(selected.slug);
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function handleSaveGlobalStyles() {
    setSaving(true);
    try {
      await api.saveFSEGlobalStyles(buildGlobalStylesPayload());
      onToast('success', 'Saved theme.json Global Styles (wp_global_styles) & purged Edge Cache');
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  if (loading || !state) {
    return <div style={{ padding: 36, textAlign: 'center', color: 'var(--gp-text-muted)' }}>Loading Visual Site Editor...</div>;
  }

  const list = railTab === 'templates' ? state.templates : state.parts;
  const previewWidth = viewport === 'mobile' ? 390 : viewport === 'tablet' ? 768 : '100%';

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      {/* Top Toolbar */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          flexWrap: 'wrap',
          padding: '10px 14px',
          borderRadius: 10,
          background: 'var(--gp-surface)',
          border: '1px solid var(--gp-border)',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <Badge tone={state.is_block_theme ? 'success' : 'info'}>
            {state.is_block_theme ? 'FSE Block Theme' : 'Hybrid / Classic Theme'} · {state.active_theme}
          </Badge>
          {selected && railTab !== 'styles' && (
            <span style={{ fontSize: 13, fontWeight: 600 }}>
              {selected.title}{' '}
              <span className="gp-mono" style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>
                ({selected.slug}.html)
              </span>
            </span>
          )}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <div className="gp-seg" title="Preview viewport">
            <button
              type="button"
              aria-label="Desktop preview"
              className={`gp-seg-btn ${viewport === 'desktop' ? 'active' : ''}`}
              onClick={() => setViewport('desktop')}
            >
              <Monitor size={13} />
            </button>
            <button
              type="button"
              aria-label="Tablet preview"
              className={`gp-seg-btn ${viewport === 'tablet' ? 'active' : ''}`}
              onClick={() => setViewport('tablet')}
            >
              <Tablet size={13} />
            </button>
            <button
              type="button"
              aria-label="Mobile preview"
              className={`gp-seg-btn ${viewport === 'mobile' ? 'active' : ''}`}
              onClick={() => setViewport('mobile')}
            >
              <Smartphone size={13} />
            </button>
          </div>

          {railTab === 'styles' ? (
            <Button size="sm" variant="primary" disabled={saving} icon={<Save size={13} />} onClick={handleSaveGlobalStyles}>
              {saving ? 'Saving...' : 'Save Global Styles'}
            </Button>
          ) : (
            <>
              {selected?.has_override && (
                <Button size="sm" variant="secondary" disabled={saving} icon={<RotateCcw size={13} />} onClick={handleResetTemplate}>
                  Reset Default
                </Button>
              )}
              <Button size="sm" variant="primary" disabled={saving || !selected} icon={<Save size={13} />} onClick={handleSaveTemplate}>
                {saving ? 'Saving...' : 'Save Template'}
              </Button>
            </>
          )}
        </div>
      </div>

      {/* Main Split-Pane Visual Site Editor */}
      <div style={{ display: 'grid', gridTemplateColumns: '230px minmax(0, 1fr)', gap: 14, alignItems: 'start' }}>
        {/* Left Rail */}
        <div
          style={{
            background: 'var(--gp-surface)',
            border: '1px solid var(--gp-border)',
            borderRadius: 10,
            padding: 12,
            display: 'flex',
            flexDirection: 'column',
            gap: 10,
          }}
        >
          <div className="gp-seg" style={{ width: '100%', display: 'grid', gridTemplateColumns: '1fr 1fr 1fr' }}>
            <button
              type="button"
              className={`gp-seg-btn ${railTab === 'templates' ? 'active' : ''}`}
              style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11 }}
              onClick={() => setRailTab('templates')}
            >
              Templates
            </button>
            <button
              type="button"
              className={`gp-seg-btn ${railTab === 'parts' ? 'active' : ''}`}
              style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11 }}
              onClick={() => setRailTab('parts')}
            >
              Parts
            </button>
            <button
              type="button"
              className={`gp-seg-btn ${railTab === 'styles' ? 'active' : ''}`}
              style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11 }}
              onClick={() => setRailTab('styles')}
            >
              Styles
            </button>
          </div>

          {railTab === 'styles' ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div style={{ fontSize: 12, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                <Paintbrush size={12} /> <code>theme.json</code> Overrides
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-fse-bg">Background Color</label>
                <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                  <input id="gp-fse-bg" type="color" value={bgColor} onChange={(e) => setBgColor(e.target.value)} style={{ width: 34, height: 32, border: 'none', background: 'none', cursor: 'pointer' }} />
                  <input className="gp-input gp-mono" value={bgColor} onChange={(e) => setBgColor(e.target.value)} style={{ fontSize: 12 }} />
                </div>
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-fse-text">Text Color</label>
                <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                  <input id="gp-fse-text" type="color" value={textColor} onChange={(e) => setTextColor(e.target.value)} style={{ width: 34, height: 32, border: 'none', background: 'none', cursor: 'pointer' }} />
                  <input className="gp-input gp-mono" value={textColor} onChange={(e) => setTextColor(e.target.value)} style={{ fontSize: 12 }} />
                </div>
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-fse-link">Accent / Link Color</label>
                <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                  <input id="gp-fse-link" type="color" value={linkColor} onChange={(e) => setLinkColor(e.target.value)} style={{ width: 34, height: 32, border: 'none', background: 'none', cursor: 'pointer' }} />
                  <input className="gp-input gp-mono" value={linkColor} onChange={(e) => setLinkColor(e.target.value)} style={{ fontSize: 12 }} />
                </div>
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-fse-fontsize">Base Font Size</label>
                <input id="gp-fse-fontsize" className="gp-input gp-mono" value={fontSize} onChange={(e) => setFontSize(e.target.value)} placeholder="16px" />
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-fse-width">Content Max Width</label>
                <input id="gp-fse-width" className="gp-input gp-mono" value={contentSize} onChange={(e) => setContentSize(e.target.value)} placeholder="840px" />
              </div>
            </div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              {list.map((it) => {
                const isActive = selected?.slug === it.slug && selected?.kind === it.kind;
                return (
                  <button
                    key={`${it.kind}:${it.slug}`}
                    type="button"
                    onClick={() => {
                      setSelected(it);
                      setDraftContent(it.content);
                    }}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 6,
                      padding: '8px 10px',
                      borderRadius: 7,
                      border: 'none',
                      background: isActive ? 'var(--gp-primary-soft)' : 'transparent',
                      color: isActive ? 'var(--gp-primary)' : 'var(--gp-text)',
                      fontWeight: isActive ? 650 : 500,
                      fontSize: 12.5,
                      cursor: 'pointer',
                      textAlign: 'left',
                    }}
                  >
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                      <LayoutTemplate size={13} style={{ flexShrink: 0 }} />
                      <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {it.title}
                      </span>
                    </span>
                    {it.has_override && <Badge tone="purple">Custom</Badge>}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {/* Center + Live Preview Split */}
        <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 1fr)', gap: 14, alignItems: 'start' }}>
          <div
            style={{
              background: 'var(--gp-surface)',
              border: '1px solid var(--gp-border)',
              borderRadius: 10,
              padding: 14,
            }}
          >
            <GutenbergBlockEditor
              value={draftContent}
              onChange={setDraftContent}
              shortcodes={shortcodes}
              minHeight={420}
            />
          </div>

          <div
            style={{
              background: 'var(--gp-surface)',
              border: '1px solid var(--gp-border)',
              borderRadius: 10,
              overflow: 'hidden',
              display: 'flex',
              flexDirection: 'column',
            }}
          >
            <div
              style={{
                padding: '9px 14px',
                borderBottom: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                fontSize: 12,
                fontWeight: 600,
              }}
            >
              <span>Live GoPress FSE Preview</span>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={previewBusy}
                icon={<RefreshCw size={12} />}
                onClick={() => refreshPreview(draftContent)}
              >
                {previewBusy ? 'Rendering...' : 'Refresh'}
              </Button>
            </div>
            <div
              style={{
                padding: viewport === 'desktop' ? 0 : 14,
                background: 'var(--gp-surface-subtle)',
                display: 'flex',
                justifyContent: 'center',
              }}
            >
              <iframe
                title="Live FSE Preview"
                srcDoc={previewHtml}
                style={{
                  width: previewWidth,
                  maxWidth: '100%',
                  height: 500,
                  border: viewport === 'desktop' ? 'none' : '1px solid var(--gp-border)',
                  borderRadius: viewport === 'desktop' ? 0 : 10,
                  background: '#fff',
                }}
              />
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
