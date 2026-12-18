import {
  Check,
  Code2,
  Copy,
  Cpu,
  ExternalLink,
  FileCode2,
  Flame,
  HardDrive,
  Lock,
  Plug,
  Puzzle,
  ShieldCheck,
  Upload,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../api/client';
import type { AdminMenuItem, ModuleOCap, ModuleSourceView, SandboxTelemetry, SecurityAuditEvent } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Card } from '../design-system/primitives/Card';
import { Drawer } from '../design-system/primitives/Drawer';
import { formatDurationMs, formatDurationUs } from '../utils/format';

function buildPluginIframeSrc(slug: string): string {
  const amp = slug.indexOf('&');
  const pageQuery = amp >= 0 ? `${encodeURIComponent(slug.slice(0, amp))}${slug.slice(amp)}` : encodeURIComponent(slug);
  return `/wp-admin/admin.php?page=${pageQuery}&embedded=1`;
}

export function PluginsView({
  adminMenus = [],
  onOpenPluginScreen,
  onToast,
  onRefreshBoot,
}: {
  adminMenus?: AdminMenuItem[];
  onOpenPluginScreen?: (slug: string) => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [sandboxes, setSandboxes] = useState<SandboxTelemetry[]>([]);
  const [report, setReport] = useState<Record<string, unknown> | null>(null);
  const [tab, setTab] = useState<'sandboxes' | 'screen' | 'audit'>('sandboxes');
  const [screenSlug, setScreenSlug] = useState('');
  const [busySlug, setBusySlug] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const [expandedShortcodes, setExpandedShortcodes] = useState<Record<string, boolean>>({});
  const [copiedCode, setCopiedCode] = useState(false);
  const zipRef = useRef<HTMLInputElement>(null);

  // Per-Plugin OCap Policy Editor Drawer
  const [policyTarget, setPolicyTarget] = useState<SandboxTelemetry | null>(null);
  const [policyDraft, setPolicyDraft] = useState<ModuleOCap | null>(null);
  const [policyNetText, setPolicyNetText] = useState('');
  const [savingPolicy, setSavingPolicy] = useState(false);

  // Live Security Audit Log
  const [auditEvents, setAuditEvents] = useState<SecurityAuditEvent[]>([]);
  const [auditCounts, setAuditCounts] = useState<Record<string, number>>({});
  const [loadingAudit, setLoadingAudit] = useState(false);

  function openPolicyEditor(sb: SandboxTelemetry) {
    setPolicyTarget(sb);
    setPolicyDraft({ ...sb.ocap, allow_net: [...(sb.ocap.allow_net || [])] });
    setPolicyNetText((sb.ocap.allow_net || []).join(', '));
  }

  async function savePolicy() {
    if (!policyTarget || !policyDraft) return;
    setSavingPolicy(true);
    try {
      const allowNet = policyNetText
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      await api.updateSandboxPolicy(policyTarget.slug, { ...policyDraft, allow_net: allowNet });
      onToast('success', `Updated OCap policy & hot-reloaded ${policyTarget.name}`);
      setPolicyTarget(null);
      await load();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSavingPolicy(false);
    }
  }

  async function loadAudit() {
    setLoadingAudit(true);
    try {
      const res = await api.getSecurityAudit();
      setAuditEvents(res.events || []);
      setAuditCounts(res.counts || {});
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setLoadingAudit(false);
    }
  }

  // Deduplicate callable plugin screens by slug so self-referencing parent+child entries never double-highlight
  const callableMenus = useMemo(() => {
    const bySlug = new Map<string, AdminMenuItem>();
    for (const m of adminMenus) {
      if (!m.has_callback) continue;
      const existing = bySlug.get(m.slug);
      // Prefer the more specific submenu title when a parent & first child share the same slug
      if (!existing || (m.parent_slug && !existing.parent_slug)) {
        bySlug.set(m.slug, m);
      }
    }
    return Array.from(bySlug.values());
  }, [adminMenus]);

  useEffect(() => {
    if (!screenSlug && callableMenus.length > 0) {
      setScreenSlug(callableMenus[0].slug);
    }
  }, [callableMenus, screenSlug]);

  // Saved TypeScript Source Code Inspector Drawer
  const [sourceView, setSourceView] = useState<ModuleSourceView | null>(null);
  const [loadingSrc, setLoadingSrc] = useState(false);

  async function load() {
    try {
      const [sbs, rep] = await Promise.all([api.listSandboxes(), api.getTranspilerReport()]);
      setSandboxes(sbs || []);
      setReport(rep);
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  useEffect(() => {
    load();
  }, []);

  async function toggleSandbox(sb: SandboxTelemetry) {
    setBusySlug(sb.slug);
    try {
      await api.toggleSandbox(sb.slug, sb.entry_file || '', !sb.active);
      onToast('success', `${!sb.active ? 'Hot-started warm sandbox for' : 'Deactivated'} ${sb.name}`);
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setBusySlug(null);
    }
  }

  async function handleZipUpload(file: File | undefined) {
    if (!file) return;
    setUploading(true);
    try {
      const res = await api.uploadPluginZip(file);
      onToast(
        'success',
        `Installed, transpiled & warmed "${res.manifest.name}" (.cas) in ${(res.duration_ms / 1000).toFixed(1)}s`,
      );
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setUploading(false);
      if (zipRef.current) zipRef.current.value = '';
    }
  }

  async function openSourceInspector(sb: SandboxTelemetry, file = '') {
    setLoadingSrc(true);
    try {
      const data = await api.getSandboxSource(sb.kind, sb.slug, file);
      setSourceView(data);
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setLoadingSrc(false);
    }
  }

  function loadScreen(slug: string) {
    setScreenSlug(slug);
  }

  const warmCount = sandboxes.filter((s) => s.warm_ready).length;
  const plugins = sandboxes.filter((s) => s.kind === 'plugin');
  const themes = sandboxes.filter((s) => s.kind === 'theme');

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Plugins & Warm .cas Sandboxes</h1>
          <p className="gp-page-subtitle">
            Each plugin & theme saves its own clean TypeScript source + standalone BLAKE3 <code>.cas</code> archive and runs in a pre-warmed OCap SliceVM isolate.
          </p>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <Button
            variant="primary"
            icon={<Upload size={14} />}
            disabled={uploading}
            onClick={() => zipRef.current?.click()}
          >
            {uploading ? 'Transpiling & Packing .cas...' : 'Upload Plugin .zip'}
          </Button>
          <input
            ref={zipRef}
            type="file"
            accept=".zip"
            hidden
            onChange={(e) => handleZipUpload(e.target.files?.[0])}
          />
        </div>
      </div>

      {/* Warm Pool & Transpiler X-Ray Strip */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(4, minmax(0, 1fr))',
          gap: 12,
          marginBottom: 16,
        }}
      >
        <div style={{ background: 'var(--gp-surface)', border: '1px solid var(--gp-border)', borderRadius: 10, padding: '12px 15px' }}>
          <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
            <Flame size={12} color="var(--gp-success)" /> Warm Ready Sandboxes
          </div>
          <div className="gp-mono" style={{ fontSize: 20, fontWeight: 700, marginTop: 2, color: 'var(--gp-success)' }}>
            {warmCount} / {sandboxes.length}
          </div>
        </div>
        <div style={{ background: 'var(--gp-surface)', border: '1px solid var(--gp-border)', borderRadius: 10, padding: '12px 15px' }}>
          <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>PHP Files Transpiled</div>
          <div className="gp-mono" style={{ fontSize: 20, fontWeight: 700, marginTop: 2 }}>
            {(() => {
              const total = Number(report?.total_files ?? 0);
              const rawClean = Number(report?.clean_files ?? 0);
              const unsup = (report?.unsupported_node_counts ?? {}) as Record<string, number>;
              const blocked = report?.security_blocked_node_counts as Record<string, number> | undefined;
              const evalCompat = !blocked && unsup.Expr_Eval ? Number(unsup.Expr_Eval) : 0;
              const effClean = total > 0 ? Math.min(rawClean + evalCompat, total) : '—';
              return `${effClean} / ${total || '—'}`;
            })()}
          </div>
        </div>
        <div style={{ background: 'var(--gp-surface)', border: '1px solid var(--gp-border)', borderRadius: 10, padding: '12px 15px' }}>
          <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>Saved TS Source</div>
          <div className="gp-mono" style={{ fontSize: 20, fontWeight: 700, marginTop: 2 }}>
            {report?.total_emitted_bytes
              ? `${(Number(report.total_emitted_bytes) / (1024 * 1024)).toFixed(1)} MB`
              : '—'}
          </div>
        </div>
        <div style={{ background: 'var(--gp-surface)', border: '1px solid var(--gp-border)', borderRadius: 10, padding: '12px 15px' }}>
          <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>Sandbox Isolation</div>
          <div style={{ marginTop: 6 }}>
            <Badge tone="success"><ShieldCheck size={11} /> Per-Module OCap</Badge>
          </div>
        </div>
      </div>

      {/* Clearly Separated View Switcher */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 14 }}>
        <div className="gp-seg">
          <button
            className={`gp-seg-btn ${tab === 'sandboxes' ? 'active' : ''}`}
            onClick={() => setTab('sandboxes')}
          >
            <Plug size={13} /> Sandboxes ({plugins.length})
          </button>
          <button
            className={`gp-seg-btn ${tab === 'screen' ? 'active' : ''}`}
            onClick={() => {
              setTab('screen');
              loadScreen(screenSlug);
            }}
          >
            <FileCode2 size={13} /> Plugin Screens ({callableMenus.length})
          </button>
          <button
            className={`gp-seg-btn ${tab === 'audit' ? 'active' : ''}`}
            onClick={() => {
              setTab('audit');
              loadAudit();
            }}
          >
            <ShieldCheck size={13} /> Security Audit
          </button>
        </div>
      </div>

      {tab === 'sandboxes' ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          {/* Plugin Sandboxes */}
          <div className="gp-table-wrap">
            <table className="gp-table">
              <thead>
                <tr>
                  <th>Plugin Module & Artifacts</th>
                  <th>Warm Pool Telemetry</th>
                  <th>OCap Policy Cage</th>
                  <th style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {plugins.map((sb) => (
                  <tr key={sb.slug}>
                    <td style={{ maxWidth: 300 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 7, flexWrap: 'wrap' }}>
                        <strong style={{ fontSize: 14 }}>{sb.name}</strong>
                        {sb.version && <Badge tone="neutral">v{sb.version}</Badge>}
                      </div>
                      <div className="gp-mono" style={{ fontSize: 11, color: 'var(--gp-text-muted)', marginTop: 4 }}>
                        <HardDrive size={10} style={{ verticalAlign: 'middle', marginRight: 3 }} />
                        plugins/{sb.slug}/plugin.cas ({(sb.cas_bytes / (1024 * 1024)).toFixed(1)} MB · {sb.ts_files} TS)
                      </div>
                      {(sb.shortcodes?.length || sb.exported_functions > 0) && (() => {
                        const scList = sb.shortcodes || [];
                        const isExpanded = Boolean(expandedShortcodes[sb.slug]);
                        const shown = isExpanded ? scList : scList.slice(0, 3);
                        return (
                          <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap', marginTop: 6, alignItems: 'center' }}>
                            {shown.map((sc) => (
                              <Badge key={sc} tone="purple">[{sc}]</Badge>
                            ))}
                            {scList.length > 3 && (
                              <button
                                type="button"
                                onClick={() =>
                                  setExpandedShortcodes((prev) => ({ ...prev, [sb.slug]: !prev[sb.slug] }))
                                }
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
                                {isExpanded ? 'Show less' : `+${scList.length - 3} more`}
                              </button>
                            )}
                            {sb.exported_functions > 0 && (
                              <Badge tone="info">{sb.exported_functions} fns</Badge>
                            )}
                          </div>
                        );
                      })()}
                    </td>
                    <td>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                        <Badge tone={sb.warm_ready ? 'success' : 'neutral'}>
                          {sb.warm_ready ? 'WARM READY' : 'STOPPED'}
                        </Badge>
                      </div>
                      {sb.warm_ready && (
                        <div className="gp-mono" style={{ fontSize: 11.5, color: 'var(--gp-text-secondary)', marginTop: 5 }}>
                          <div>
                            <Cpu size={11} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                            {sb.last_isolate_us > 0 ? formatDurationUs(sb.last_isolate_us) : 'primed'} · boot {formatDurationMs(sb.boot_ms)}
                          </div>
                          <div style={{ color: 'var(--gp-text-muted)' }}>
                            calls: {sb.total_calls} · fuel: {sb.last_fuel_used.toLocaleString()}
                          </div>
                        </div>
                      )}
                    </td>
                    <td>
                      <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap', maxWidth: 230 }}>
                        <Badge tone="neutral">
                          <Lock size={10} /> {Math.round(sb.ocap.fuel_limit / 1_000_000)}M fuel
                        </Badge>
                        <Badge tone="neutral">{sb.ocap.memory_mb} MB</Badge>
                        <Badge tone={sb.ocap.allow_db_write ? 'warning' : 'success'}>
                          DB {sb.ocap.allow_db_write ? 'R/W' : 'RO'}
                        </Badge>
                        <Badge tone={sb.ocap.allow_mail ? 'warning' : 'success'}>
                          Mail {sb.ocap.allow_mail ? 'On' : 'Off'}
                        </Badge>
                      </div>
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      <div style={{ display: 'inline-flex', flexWrap: 'wrap', justifyContent: 'flex-end', gap: 6 }}>
                        {(() => {
                          const primaryMenu = callableMenus.find((m) => m.module_slug === sb.slug);
                          if (!sb.active || !primaryMenu || !onOpenPluginScreen) return null;
                          return (
                            <Button
                              size="sm"
                              variant="ghost"
                              icon={<Puzzle size={13} />}
                              onClick={() => onOpenPluginScreen(primaryMenu.slug)}
                            >
                              Admin UI
                            </Button>
                          );
                        })()}
                        <Button
                          size="sm"
                          variant="ghost"
                          icon={<Lock size={13} />}
                          onClick={() => openPolicyEditor(sb)}
                        >
                          OCap
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          icon={<Code2 size={13} />}
                          onClick={() => openSourceInspector(sb)}
                        >
                          TS
                        </Button>
                        <Button
                          size="sm"
                          variant={sb.active ? 'secondary' : 'primary'}
                          disabled={busySlug === sb.slug}
                          onClick={() => toggleSandbox(sb)}
                        >
                          {busySlug === sb.slug ? 'Swapping...' : sb.active ? 'Deactivate' : 'Activate'}
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {/* Standalone Theme Sandboxes */}
          {themes.length > 0 && (
            <Card title="Standalone Theme .cas Sandboxes" subtitle="Each theme compiles its own isolated theme.cas + saved TS source">
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))', gap: 12 }}>
                {themes.map((th) => (
                  <div
                    key={th.slug}
                    style={{
                      border: th.warm_ready ? '1px solid var(--gp-primary)' : '1px solid var(--gp-border)',
                      borderRadius: 10,
                      padding: 13,
                      background: 'var(--gp-surface-subtle)',
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 6,
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <strong>{th.name}</strong>
                      <Badge tone={th.warm_ready ? 'success' : 'neutral'}>
                        {th.warm_ready
                          ? `WARM · ${th.last_isolate_us > 0 ? formatDurationUs(th.last_isolate_us) : formatDurationMs(th.boot_ms)}`
                          : 'STANDBY'}
                      </Badge>
                    </div>
                    <div className="gp-mono" style={{ fontSize: 11, color: 'var(--gp-text-muted)' }}>
                      themes/{th.slug}/theme.cas · {(th.cas_bytes / (1024 * 1024)).toFixed(1)} MB · {th.ts_files} TS files
                    </div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: 4 }}>
                      <Badge tone="neutral">{th.ocap.memory_mb} MB · DB RO</Badge>
                      <Button size="sm" variant="secondary" icon={<Code2 size={12} />} onClick={() => openSourceInspector(th)}>
                        Inspect Saved TS
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            </Card>
          )}
        </div>
      ) : tab === 'audit' ? (
        <Card
          title="Zero-Trust OCap Security Audit Log"
          subtitle="Real-time record of blocked capability denials, outbound network/SSRF blocks, and OCap policy changes"
          actions={
            <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              {Object.entries(auditCounts).map(([k, v]) => (
                <Badge key={k} tone="warning">
                  {k}: {v}
                </Badge>
              ))}
              <Button size="sm" variant="secondary" disabled={loadingAudit} onClick={loadAudit}>
                {loadingAudit ? 'Refreshing...' : 'Refresh'}
              </Button>
            </div>
          }
        >
          {auditEvents.length === 0 ? (
            <div style={{ padding: 28, textAlign: 'center', color: 'var(--gp-text-muted)' }}>
              No security enforcement events recorded yet. All sandboxes are operating within their declared OCap policies.
            </div>
          ) : (
            <div className="gp-table-wrap">
              <table className="gp-table">
                <thead>
                  <tr>
                    <th>Time</th>
                    <th>Plugin</th>
                    <th>Event</th>
                    <th>Action</th>
                    <th>Target / Detail</th>
                  </tr>
                </thead>
                <tbody>
                  {auditEvents.map((ev, idx) => (
                    <tr key={`${ev.timestamp}-${idx}`}>
                      <td className="gp-mono" style={{ fontSize: 11.5, whiteSpace: 'nowrap' }}>
                        {new Date(ev.timestamp).toLocaleTimeString()}
                      </td>
                      <td className="gp-mono" style={{ fontSize: 12 }}>
                        {ev.plugin_slug}
                      </td>
                      <td>
                        <Badge tone={ev.action === 'blocked' ? 'danger' : 'info'}>{ev.event_type}</Badge>
                      </td>
                      <td>
                        <strong>{ev.action}</strong>
                      </td>
                      <td style={{ fontSize: 12.5 }}>
                        {ev.target && <code style={{ marginRight: 6 }}>{ev.target}</code>}
                        <span style={{ color: 'var(--gp-text-muted)' }}>{ev.detail}</span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      ) : (
        <Card
          title="Discovered Plugin Admin Screens"
          subtitle="Automatically discovered from add_menu_page / add_submenu_page / add_options_page across all warm SliceVM plugin sandboxes"
          actions={
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {callableMenus.map((m) => {
                const modPrefix = m.module_name && !m.menu_title.toLowerCase().startsWith(m.module_name.toLowerCase())
                  ? `${m.module_name} › `
                  : '';
                return (
                  <Button
                    key={m.slug}
                    size="sm"
                    variant={screenSlug === m.slug ? 'primary' : 'secondary'}
                    onClick={() => loadScreen(m.slug)}
                  >
                    {modPrefix}{m.menu_title}
                  </Button>
                );
              })}
              {screenSlug && onOpenPluginScreen && (
                <Button
                  size="sm"
                  variant="ghost"
                  icon={<ExternalLink size={12} />}
                  onClick={() => onOpenPluginScreen(screenSlug)}
                >
                  Full Workspace
                </Button>
              )}
            </div>
          }
        >
          {screenSlug ? (
            <iframe
              key={screenSlug}
              src={buildPluginIframeSrc(screenSlug)}
              title={screenSlug}
              style={{
                width: '100%',
                minHeight: 560,
                border: '1px solid var(--gp-border)',
                borderRadius: 8,
                background: 'var(--gp-surface)',
              }}
            />
          ) : (
            <div style={{ padding: 24, textAlign: 'center', color: 'var(--gp-text-muted)' }}>
              No active plugin has registered an admin screen yet. Activate or upload a plugin to discover its screens automatically.
            </div>
          )}
        </Card>
      )}

      {/* Saved TypeScript Source Code Inspector Drawer */}
      <Drawer
        open={Boolean(sourceView)}
        title={sourceView ? `Saved TS Source · ${sourceView.slug}` : 'Saved TS Source'}
        subtitle={sourceView ? `bundles/${sourceView.kind}s/${sourceView.slug}/ts/mods/` : ''}
        width={760}
        onClose={() => setSourceView(null)}
      >
        {sourceView && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12, height: 'calc(100vh - 115px)' }}>
            <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <label className="gp-label" htmlFor="gp-ts-module-select" style={{ marginBottom: 0, whiteSpace: 'nowrap' }}>
                TS Module ({sourceView.files.length}):
              </label>
              <select
                id="gp-ts-module-select"
                name="ts_module"
                className="gp-select gp-mono"
                style={{ fontSize: 12, flex: 1 }}
                value={sourceView.selected}
                disabled={loadingSrc}
                onChange={(e) => {
                  const found = sandboxes.find((s) => s.slug === sourceView.slug && s.kind === sourceView.kind);
                  if (found) openSourceInspector(found, e.target.value);
                }}
              >
                {sourceView.files.map((f) => (
                  <option key={f} value={f}>
                    {f}
                  </option>
                ))}
              </select>
              <Button
                size="sm"
                variant="secondary"
                icon={copiedCode ? <Check size={13} /> : <Copy size={13} />}
                onClick={() => {
                  navigator.clipboard?.writeText(sourceView.code || '');
                  setCopiedCode(true);
                  setTimeout(() => setCopiedCode(false), 1800);
                }}
              >
                {copiedCode ? 'Copied' : 'Copy'}
              </Button>
            </div>

            <pre
              className="gp-mono"
              style={{
                margin: 0,
                padding: 14,
                borderRadius: 9,
                background: '#0f1218',
                color: '#e2e8f0',
                fontSize: 11.5,
                lineHeight: 1.55,
                overflowX: 'auto',
                overflowY: 'auto',
                flex: 1,
                border: '1px solid var(--gp-border)',
                fontVariantLigatures: 'none',
              }}
            >
              {sourceView.code || '// Empty module'}
            </pre>
          </div>
        )}
      </Drawer>

      {/* Per-Plugin OCap Capability Policy Editor Drawer */}
      <Drawer
        open={Boolean(policyTarget && policyDraft)}
        title={policyTarget ? `OCap Policy · ${policyTarget.name}` : 'OCap Policy'}
        subtitle="Least-privilege sandbox capabilities enforced by GoPress Core & SliceVM (hot-reloads sandbox on save)"
        width={520}
        onClose={() => setPolicyTarget(null)}
      >
        {policyTarget && policyDraft && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: 12, borderRadius: 8, border: '1px solid var(--gp-border)' }}>
              <div>
                <strong>Database Write Access (DB R/W)</strong>
                <div style={{ fontSize: 12, color: 'var(--gp-text-muted)' }}>Allow INSERT / UPDATE / DELETE and option mutations</div>
              </div>
              <input
                type="checkbox"
                checked={policyDraft.allow_db_write}
                onChange={(e) => setPolicyDraft({ ...policyDraft, allow_db_write: e.target.checked })}
              />
            </label>

            <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: 12, borderRadius: 8, border: '1px solid var(--gp-border)' }}>
              <div>
                <strong>Outbound Email (wp_mail)</strong>
                <div style={{ fontSize: 12, color: 'var(--gp-text-muted)' }}>Allow plugin to dispatch SMTP/Mailpit messages</div>
              </div>
              <input
                type="checkbox"
                checked={policyDraft.allow_mail}
                onChange={(e) => setPolicyDraft({ ...policyDraft, allow_mail: e.target.checked })}
              />
            </label>

            <div>
              <label className="gp-label" htmlFor="gp-ocap-allow-net">Allowed Outbound Domains (comma-separated, empty = deny all)</label>
              <input
                id="gp-ocap-allow-net"
                name="allow_net"
                className="gp-input gp-mono"
                placeholder="api.akismet.com, api.stripe.com"
                value={policyNetText}
                onChange={(e) => setPolicyNetText(e.target.value)}
              />
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
              <div>
                <label className="gp-label" htmlFor="gp-ocap-fuel-limit">CPU Fuel Limit (instructions)</label>
                <input
                  id="gp-ocap-fuel-limit"
                  name="fuel_limit"
                  type="number"
                  className="gp-input gp-mono"
                  min={1000000}
                  max={5000000000}
                  step={1000000}
                  value={policyDraft.fuel_limit}
                  onChange={(e) => setPolicyDraft({ ...policyDraft, fuel_limit: Number(e.target.value) || 200000000 })}
                />
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-ocap-memory-mb">Memory Cap (MB)</label>
                <input
                  id="gp-ocap-memory-mb"
                  name="memory_mb"
                  type="number"
                  className="gp-input gp-mono"
                  min={64}
                  max={2048}
                  step={64}
                  value={policyDraft.memory_mb}
                  onChange={(e) => setPolicyDraft({ ...policyDraft, memory_mb: Number(e.target.value) || 512 })}
                />
              </div>
            </div>

            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 8 }}>
              <Button variant="secondary" onClick={() => setPolicyTarget(null)}>
                Cancel
              </Button>
              <Button variant="primary" disabled={savingPolicy} onClick={savePolicy}>
                {savingPolicy ? 'Saving & Hot-Reloading...' : 'Save OCap Policy'}
              </Button>
            </div>
          </div>
        )}
      </Drawer>
    </div>
  );
}
