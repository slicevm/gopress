import { Database, Download, ExternalLink, Puzzle, Trash2, Wrench } from 'lucide-react';
import { useState } from 'react';
import { api } from '../api/client';
import type { AdminNavNode } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Card } from '../design-system/primitives/Card';
import type { NavSection } from '../design-system/patterns/AppShell';

export function ToolsView({
  toolsNode,
  onNavigate,
  onLaunchImporter,
  onToast,
  onRefreshBoot,
}: {
  toolsNode?: AdminNavNode;
  onNavigate: (n: NavSection) => void;
  onLaunchImporter: () => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [purging, setPurging] = useState(false);

  const pluginTools = (toolsNode?.children || []).filter((c) => c.kind === 'plugin');

  async function handlePurgeCache() {
    setPurging(true);
    try {
      await api.purgeCache();
      onToast('success', 'Full-page Edge & Object caches purged cleanly.');
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setPurging(false);
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Tools</h1>
          <p className="gp-page-subtitle">
            Site utilities, WordPress migration importer, cache management, and plugin tools registered under <code>tools.php</code>.
          </p>
        </div>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))', gap: 14, alignItems: 'stretch' }}>
        <Card
          title="Import WordPress Site"
          subtitle="Migrate themes, plugins, media, and serialized DB tables into GoPress SliceVM sandboxes"
        >
          <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
            <p style={{ margin: '0 0 16px', color: 'var(--gp-text-secondary)', fontSize: 13, flex: 1 }}>
              Connect via SFTP/FTP + MariaDB or use the AI Site Importer mode to inventory, rewrite URLs safely, and compile plugins into <code>.cas</code> bundles.
            </p>
            <div>
              <Button variant="primary" size="sm" icon={<Download size={14} />} onClick={onLaunchImporter}>
                Open Site Importer
              </Button>
            </div>
          </div>
        </Card>

        <Card
          title="Edge & Object Cache Control"
          subtitle="Flush two-tier RAM / Valkey full-page cache and WordPress object cache"
        >
          <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
            <p style={{ margin: '0 0 16px', color: 'var(--gp-text-secondary)', fontSize: 13, flex: 1 }}>
              Instantly invalidate cached anonymous pages and stale transients across GoPress Core and Valkey.
            </p>
            <div>
              <Button
                variant="secondary"
                size="sm"
                icon={<Trash2 size={14} />}
                disabled={purging}
                onClick={handlePurgeCache}
              >
                {purging ? 'Purging...' : 'Purge All Caches'}
              </Button>
            </div>
          </div>
        </Card>

        <Card
          title="Parity Showcase & Telemetry"
          subtitle="Live side-by-side GoPress vs PHP WordPress inspector & request traces"
        >
          <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
            <p style={{ margin: '0 0 16px', color: 'var(--gp-text-secondary)', fontSize: 13, flex: 1 }}>
              Inspect SQL traces, hook firing order, and SliceVM isolate timings in real time.
            </p>
            <div>
              <a href="/_gopress/" target="_blank" rel="noreferrer" style={{ textDecoration: 'none' }}>
                <Button variant="secondary" size="sm" icon={<ExternalLink size={13} />}>
                  Open Inspector
                </Button>
              </a>
            </div>
          </div>
        </Card>
      </div>

      {pluginTools.length > 0 && (
        <Card
          title="Installed Plugin Tools"
          subtitle="Screens registered via add_management_page() / add_submenu_page('tools.php', ...)"
        >
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))', gap: 12 }}>
            {pluginTools.map((pt) => (
              <div
                key={pt.slug}
                style={{
                  border: '1px solid var(--gp-border)',
                  borderRadius: 10,
                  padding: 14,
                  background: 'var(--gp-surface-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                  <strong style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <Wrench size={14} /> {pt.label}
                  </strong>
                  {pt.module_slug && (
                    <Badge tone="neutral">
                      <Database size={10} /> {pt.module_slug}
                    </Badge>
                  )}
                </div>
                <div className="gp-mono" style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>
                  {pt.url || `/wp-admin/tools.php?page=${pt.slug}`}
                </div>
                <div>
                  <Button
                    size="sm"
                    variant="secondary"
                    icon={<Puzzle size={13} />}
                    onClick={() => onNavigate(pt.id as NavSection)}
                  >
                    Open {pt.label}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}
    </div>
  );
}
