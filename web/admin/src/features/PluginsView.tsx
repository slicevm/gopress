import {
  Code2,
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
import { useEffect, useRef, useState } from 'react';
import { api } from '../api/client';
import type { AdminMenuItem, ModuleSourceView, SandboxTelemetry } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Card } from '../design-system/primitives/Card';
import { Drawer } from '../design-system/primitives/Drawer';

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
  const [tab, setTab] = useState<'sandboxes' | 'screen'>('sandboxes');
  const [screenSlug, setScreenSlug] = useState('');
  const [busySlug, setBusySlug] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const zipRef = useRef<HTMLInputElement>(null);

  const callableMenus = adminMenus.filter((m) => m.has_callback);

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
          <div className="gp-seg">
            <button
              className={`gp-seg-btn ${tab === 'sandboxes' ? 'active' : ''}`}
              onClick={() => setTab('sandboxes')}
            >
              <Plug size={13} /> Sandboxes
            </button>
            <button
              className={`gp-seg-btn ${tab === 'screen' ? 'active' : ''}`}
              onClick={() => {
                setTab('screen');
                loadScreen(screenSlug);
              }}
            >
              <FileCode2 size={13} /> Plugin Screens
            </button>
          </div>
        </div>
      </div>

      {/* Warm Pool & Transpiler X-Ray Strip */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(4, minmax(0, 1fr))',
          gap: 12,
          marginBottom: 18,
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
            {String(report?.clean_files ?? '—')} / {String(report?.total_files ?? '—')}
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
                      {(sb.shortcodes?.length || sb.exported_functions > 0) && (
                        <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap', marginTop: 6 }}>
                          {sb.shortcodes?.map((sc) => (
                            <Badge key={sc} tone="purple">[{sc}]</Badge>
                          ))}
                          {sb.exported_functions > 0 && (
                            <Badge tone="info">{sb.exported_functions} fns</Badge>
                          )}
                        </div>
                      )}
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
                            {sb.last_isolate_us > 0 ? `${sb.last_isolate_us} µs` : 'primed'} · boot {sb.boot_ms}ms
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
                      <div style={{ display: 'inline-flex', gap: 6 }}>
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
                        {th.warm_ready ? `WARM · ${th.last_isolate_us || th.boot_ms}${th.last_isolate_us ? ' µs' : 'ms'}` : 'STANDBY'}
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
      ) : (
        <Card
          title="Discovered Plugin Admin Screens"
          subtitle="Automatically discovered from add_menu_page / add_submenu_page / add_options_page across all warm SliceVM plugin sandboxes"
          actions={
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {callableMenus.map((m) => (
                <Button
                  key={`${m.module_slug}:${m.slug}`}
                  size="sm"
                  variant={screenSlug === m.slug ? 'primary' : 'secondary'}
                  onClick={() => loadScreen(m.slug)}
                >
                  {m.menu_title}
                </Button>
              ))}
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
              src={`/wp-admin/admin.php?page=${encodeURIComponent(screenSlug)}&embedded=1`}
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
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <label className="gp-label" style={{ marginBottom: 0, whiteSpace: 'nowrap' }}>
                TS Module ({sourceView.files.length}):
              </label>
              <select
                className="gp-select gp-mono"
                style={{ fontSize: 12 }}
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
                maxHeight: '68vh',
                border: '1px solid var(--gp-border)',
              }}
            >
              {sourceView.code || '// Empty module'}
            </pre>
          </div>
        )}
      </Drawer>
    </div>
  );
}
