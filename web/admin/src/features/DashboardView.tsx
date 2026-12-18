import { Activity, Cpu, ExternalLink, FileText, Image, MessageSquare, Plug, RefreshCw, Send, ShieldCheck, Zap } from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { BootstrapData, TraceItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Card } from '../design-system/primitives/Card';
import type { NavSection } from '../design-system/patterns/AppShell';
import { formatDurationUs } from '../utils/format';

export function DashboardView({
  boot,
  onNavigate,
  onToast,
  onRefreshBoot,
}: {
  boot: BootstrapData;
  onNavigate: (n: NavSection) => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [saving, setSaving] = useState(false);
  const [purging, setPurging] = useState(false);
  const [traces, setTraces] = useState<TraceItem[]>([]);
  const [showAllShortcodes, setShowAllShortcodes] = useState(false);
  const [showAllNamespaces, setShowAllNamespaces] = useState(false);

  useEffect(() => {
    api.getTraces().then(setTraces).catch(() => {});
  }, []);

  async function saveQuickDraft(e: React.FormEvent) {
    e.preventDefault();
    if (!title.trim()) return;
    setSaving(true);
    try {
      await api.createPost({
        title: title.trim(),
        content: body.trim() ? `<!-- wp:paragraph --><p>${body.trim()}</p><!-- /wp:paragraph -->` : '',
        status: 'draft',
        post_type: 'post',
      });
      setTitle('');
      setBody('');
      onToast('success', 'Quick draft saved to WordPress database');
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  const statCards = [
    { label: 'Published & Draft Posts', value: boot.counts.posts, icon: <FileText size={17} color="var(--gp-primary)" />, nav: 'posts' as NavSection },
    { label: 'Pages', value: boot.counts.pages, icon: <FileText size={17} color="#0d9488" />, nav: 'pages' as NavSection },
    { label: 'Media Assets', value: boot.counts.media, icon: <Image size={17} color="#7c3aed" />, nav: 'media' as NavSection },
    { label: 'Comments', value: boot.counts.comments, icon: <MessageSquare size={17} color="#d97706" />, nav: 'comments' as NavSection },
  ];

  const lastUs = Number(boot.slicevm?.last_isolate_us ?? boot.slicevm?.last_duration_us ?? 0);
  const lastFuel = Number(boot.slicevm?.last_fuel_used ?? 0);

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Good to see you, {boot.user?.display_name || boot.user?.login}</h1>
          <p className="gp-page-subtitle">
            GoPress Core + {String(boot.slicevm?.runtime || 'SliceVM')} zero-trust sandbox running{' '}
            <strong>{boot.active_theme}</strong> with{' '}
            <strong>{boot.active_plugins.length} active plugins</strong>.
          </p>
        </div>
        <div style={{ display: 'flex', gap: 10 }}>
          <a href="/" target="_blank" rel="noreferrer">
            <Button variant="secondary" icon={<ExternalLink size={14} />}>
              View Live Site
            </Button>
          </a>
          <a href="/_gopress/" target="_blank" rel="noreferrer">
            <Button variant="primary" icon={<Activity size={14} />}>
              Parity Showcase
            </Button>
          </a>
        </div>
      </div>

      {/* KPI Row */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(4, minmax(0, 1fr))',
          gap: 14,
          marginBottom: 20,
        }}
      >
        {statCards.map((s) => (
          <div
            key={s.label}
            onClick={() => onNavigate(s.nav)}
            style={{
              background: 'var(--gp-surface)',
              border: '1px solid var(--gp-border)',
              borderRadius: 'var(--gp-radius-md)',
              padding: '16px 18px',
              cursor: 'pointer',
              boxShadow: 'var(--gp-shadow-xs)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
            }}
          >
            <div>
              <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--gp-text-muted)' }}>{s.label}</div>
              <div style={{ fontSize: 26, fontWeight: 750, marginTop: 4, letterSpacing: '-0.02em' }}>{s.value}</div>
            </div>
            <div
              style={{
                width: 40,
                height: 40,
                borderRadius: 10,
                background: 'var(--gp-surface-subtle)',
                border: '1px solid var(--gp-border)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              {s.icon}
            </div>
          </div>
        ))}
      </div>

      {/* Main 2-Column Asana Grid */}
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(340px, 1fr))', gap: 18 }}>
        <Card
          title="Quick Draft"
          subtitle="Creates a native Gutenberg paragraph post directly in wp_posts"
        >
          <form onSubmit={saveQuickDraft} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div>
              <label className="gp-label" htmlFor="gp-quick-draft-title">Post Title</label>
              <input
                id="gp-quick-draft-title"
                name="title"
                className="gp-input"
                placeholder="What's on your mind?"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
              />
            </div>
            <div>
              <label className="gp-label" htmlFor="gp-quick-draft-body">Content</label>
              <textarea
                id="gp-quick-draft-body"
                name="content"
                className="gp-textarea"
                placeholder="Write a quick note or idea..."
                value={body}
                onChange={(e) => setBody(e.target.value)}
                style={{ minHeight: 92 }}
              />
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
              <Button variant="primary" type="submit" disabled={saving || !title.trim()} icon={<Send size={14} />}>
                {saving ? 'Saving...' : 'Save Draft'}
              </Button>
            </div>
          </form>
        </Card>

        <Card
          title="SliceVM Zero-Trust Health"
          subtitle="Live isolate runtime & WordPress capability telemetry"
          actions={<Badge tone="success"><ShieldCheck size={11} /> OCap Enforced</Badge>}
        >
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12, marginBottom: 14 }}>
            <div style={{ padding: 12, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
              <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                <Cpu size={12} /> Last Isolate Latency
              </div>
              <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 4 }}>
                {lastUs ? formatDurationUs(lastUs) : 'Warm'}
              </div>
            </div>
            <div style={{ padding: 12, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
              <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                <Plug size={12} /> Last Fuel Consumed
              </div>
              <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 4 }}>
                {lastFuel ? lastFuel.toLocaleString() : '—'}
              </div>
            </div>
          </div>

          <div style={{ fontSize: 12.5, display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 12 }}>
              <span style={{ color: 'var(--gp-text-muted)', whiteSpace: 'nowrap', paddingTop: 2 }}>
                Dynamic Shortcodes <strong style={{ color: 'var(--gp-text)' }}>({boot.shortcodes.length})</strong>
              </span>
              <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                {(showAllShortcodes ? boot.shortcodes : boot.shortcodes.slice(0, 4)).map((sc) => (
                  <Badge key={sc} tone="purple">[{sc}]</Badge>
                ))}
                {boot.shortcodes.length > 4 && (
                  <button
                    type="button"
                    onClick={() => setShowAllShortcodes((v) => !v)}
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      padding: '2px 8px',
                      borderRadius: 9999,
                      fontSize: 11.5,
                      fontWeight: 600,
                      lineHeight: 1.4,
                      cursor: 'pointer',
                      background: 'var(--gp-surface-subtle)',
                      color: 'var(--gp-text-secondary)',
                      border: '1px solid var(--gp-border-strong)',
                    }}
                  >
                    {showAllShortcodes ? 'Show less' : `+${boot.shortcodes.length - 4} more`}
                  </button>
                )}
              </div>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 12 }}>
              <span style={{ color: 'var(--gp-text-muted)', whiteSpace: 'nowrap', paddingTop: 2 }}>
                REST Namespaces <strong style={{ color: 'var(--gp-text)' }}>({boot.rest_namespaces.length})</strong>
              </span>
              <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                {(showAllNamespaces ? boot.rest_namespaces : boot.rest_namespaces.slice(0, 4)).map((ns) => (
                  <Badge key={ns} tone="info">{ns}</Badge>
                ))}
                {boot.rest_namespaces.length > 4 && (
                  <button
                    type="button"
                    onClick={() => setShowAllNamespaces((v) => !v)}
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      padding: '2px 8px',
                      borderRadius: 9999,
                      fontSize: 11.5,
                      fontWeight: 600,
                      lineHeight: 1.4,
                      cursor: 'pointer',
                      background: 'var(--gp-surface-subtle)',
                      color: 'var(--gp-text-secondary)',
                      border: '1px solid var(--gp-border-strong)',
                    }}
                  >
                    {showAllNamespaces ? 'Show less' : `+${boot.rest_namespaces.length - 4} more`}
                  </button>
                )}
              </div>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <span style={{ color: 'var(--gp-text-muted)' }}>AI Provider Status</span>
              <Badge tone={boot.ai_configured ? 'success' : 'warning'}>
                {boot.ai_configured ? 'OpenAI / OpenRouter Active' : 'Built-In Tool Copilot'}
              </Badge>
            </div>
          </div>
        </Card>
      </div>

      {/* Edge & Object Cache Strip */}
      {boot.page_cache && (
        <div style={{ marginTop: 18 }}>
          <Card
            title="Edge Page Cache & Valkey/Redis Object Cache"
            subtitle={`Backend: ${boot.object_cache?.backend || boot.page_cache.backend} · TTL ${boot.page_cache.ttl_seconds}s · Automatic invalidation on content/option changes`}
            actions={
              <Button
                size="sm"
                variant="secondary"
                disabled={purging}
                icon={<RefreshCw size={13} />}
                onClick={async () => {
                  setPurging(true);
                  try {
                    await api.purgeCache();
                    onToast('success', 'Edge page cache purged');
                    onRefreshBoot();
                  } catch (err) {
                    onToast('error', (err as Error).message);
                  } finally {
                    setPurging(false);
                  }
                }}
              >
                {purging ? 'Purging...' : 'Purge Edge Cache'}
              </Button>
            }
          >
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, minmax(0, 1fr))', gap: 12 }}>
              <div style={{ padding: 11, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
                <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                  <Zap size={12} color="var(--gp-success)" /> Edge Cache Hits
                </div>
                <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 3, color: 'var(--gp-success)' }}>
                  {boot.page_cache.hits.toLocaleString()}
                </div>
              </div>
              <div style={{ padding: 11, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
                <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>Edge Misses / Bypasses</div>
                <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 3 }}>
                  {boot.page_cache.misses} / {boot.page_cache.bypasses}
                </div>
              </div>
              <div style={{ padding: 11, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
                <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>Object Cache Hit Ratio</div>
                <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 3 }}>
                  {boot.object_cache ? `${Math.round(boot.object_cache.hit_ratio * 100)}%` : '—'}
                </div>
              </div>
              <div style={{ padding: 11, borderRadius: 8, background: 'var(--gp-surface-subtle)', border: '1px solid var(--gp-border)' }}>
                <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>Cached Keys / Purges</div>
                <div className="gp-mono" style={{ fontSize: 18, fontWeight: 700, marginTop: 3 }}>
                  {boot.object_cache?.entries ?? 0} / {boot.page_cache.purges}
                </div>
              </div>
            </div>
          </Card>
        </div>
      )}

      {/* Recent Request Lifecycle Traces */}
      {traces.length > 0 && (
        <div style={{ marginTop: 20 }}>
          <Card title="Recent WordPress Lifecycle Traces" subtitle="Last requests executed through GoPress hooks & SQLite/MariaDB">
            <div className="gp-table-wrap" style={{ border: 'none', boxShadow: 'none' }}>
              <table className="gp-table">
                <thead>
                  <tr>
                    <th>Method</th>
                    <th>Path</th>
                    <th>Status</th>
                    <th>Duration</th>
                  </tr>
                </thead>
                <tbody>
                  {traces.slice(0, 6).map((t, idx) => (
                    <tr key={idx}>
                      <td><Badge tone="neutral">{String(t.Method || t.method || 'GET')}</Badge></td>
                      <td className="gp-mono" style={{ fontSize: 12.5 }}>{String(t.Path || t.path || '/')}</td>
                      <td><Badge tone="success">{String(t.Status || t.status || 200)}</Badge></td>
                      <td className="gp-mono" style={{ fontSize: 12 }}>
                        {t.duration_ms !== undefined
                          ? `${Number(t.duration_ms).toFixed(2)} ms`
                          : t.DurationMs !== undefined
                            ? `${Number(t.DurationMs).toFixed(2)} ms`
                            : '—'}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        </div>
      )}
    </div>
  );
}
