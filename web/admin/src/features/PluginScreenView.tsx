import { ArrowLeft, ExternalLink, RefreshCw, ShieldCheck } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import type { AdminMenuGroup, AdminMenuItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';

function buildScreenUrl(slug: string, parentFile: string | undefined, embedded: boolean, darkMode: boolean): string {
  // Handle full URLs registered as WordPress submenu slugs (e.g. Elementor's kit-library hash route)
  if (/^https?:\/\//i.test(slug)) {
    try {
      const u = new URL(slug);
      if (embedded) {
        u.searchParams.set('embedded', '1');
        u.searchParams.set('theme', darkMode ? 'dark' : 'light');
      }
      return u.pathname + u.search + u.hash;
    } catch {
      return slug;
    }
  }
  const isDirectPhp = slug.startsWith('edit.php') || slug.startsWith('post-new.php');
  let base: string;
  if (isDirectPhp) {
    base = `/wp-admin/${slug}`;
  } else {
    const file = parentFile && parentFile.endsWith('.php') && !parentFile.includes('?') ? parentFile : 'admin.php';
    // Split query-carrying slugs (e.g. `wc-admin&path=/extensions`) so only the base `page` slug is encoded
    const amp = slug.indexOf('&');
    const pageQuery = amp >= 0 ? `${encodeURIComponent(slug.slice(0, amp))}${slug.slice(amp)}` : encodeURIComponent(slug);
    base = `/wp-admin/${file}?page=${pageQuery}`;
  }
  if (!embedded) return base;
  const hashIdx = base.indexOf('#');
  const beforeHash = hashIdx >= 0 ? base.slice(0, hashIdx) : base;
  const hashPart = hashIdx >= 0 ? base.slice(hashIdx) : '';
  const sep = beforeHash.includes('?') ? '&' : '?';
  return `${beforeHash}${sep}embedded=1&theme=${darkMode ? 'dark' : 'light'}${hashPart}`;
}

function stripEmbeddedParams(rawUrl: string): string {
  try {
    const u = new URL(rawUrl, window.location.origin);
    u.searchParams.delete('embedded');
    u.searchParams.delete('theme');
    u.searchParams.delete('_r');
    return u.pathname + u.search + u.hash;
  } catch {
    return rawUrl;
  }
}

export function PluginScreenView({
  pageSlug,
  menuGroups,
  adminMenus,
  darkMode,
  onSelectScreen,
  onBackToPlugins,
}: {
  pageSlug: string;
  menuGroups: AdminMenuGroup[];
  adminMenus: AdminMenuItem[];
  darkMode: boolean;
  onSelectScreen: (slug: string) => void;
  onBackToPlugins: () => void;
}) {
  const [reloadNonce, setReloadNonce] = useState(0);
  const [iframeHeight, setIframeHeight] = useState(680);
  const [liveUrl, setLiveUrl] = useState('');
  const [loading, setLoading] = useState(true);

  // Locate owning group & exact menu item
  const { group, item } = useMemo(() => {
    for (const g of menuGroups) {
      if (g.slug === pageSlug) {
        return { group: g, item: adminMenus.find((m) => m.slug === pageSlug) || null };
      }
      const child = g.children.find((c) => c.slug === pageSlug);
      if (child) {
        return { group: g, item: child };
      }
    }
    return {
      group: null,
      item: adminMenus.find((m) => m.slug === pageSlug) || null,
    };
  }, [pageSlug, menuGroups, adminMenus]);

  const parentFile = item?.parent_slug && item.parent_slug.endsWith('.php') ? item.parent_slug : group?.parent_file;
  const iframeSrc = useMemo(() => {
    const url = buildScreenUrl(pageSlug, parentFile, true, darkMode);
    return reloadNonce > 0 ? `${url}&_r=${reloadNonce}` : url;
  }, [pageSlug, parentFile, darkMode, reloadNonce]);

  const fullTabUrl = useMemo(() => buildScreenUrl(pageSlug, parentFile, false, darkMode), [pageSlug, parentFile, darkMode]);

  useEffect(() => {
    setLiveUrl(fullTabUrl);
    setIframeHeight(680);
    setLoading(true);
  }, [fullTabUrl, reloadNonce]);

  useEffect(() => {
    function onMsg(ev: MessageEvent) {
      if (ev.origin !== window.location.origin) return;
      const d = ev.data;
      if (d && d.type === 'gopress-plugin-screen') {
        if (typeof d.height === 'number' && d.height > 240) {
          setIframeHeight(Math.min(Math.max(d.height + 32, 560), 4000));
        }
        if (typeof d.url === 'string' && d.url) {
          setLiveUrl(stripEmbeddedParams(d.url));
        }
      }
    }
    window.addEventListener('message', onMsg);
    return () => window.removeEventListener('message', onMsg);
  }, []);

  const title = item?.title || item?.menu_title || group?.menu_title || pageSlug;
  const moduleName = item?.module_name || group?.module_name || 'Plugin Sandbox';
  const moduleSlug = item?.module_slug || group?.module_slug || '';

  // Build sibling tabs if the group has submenus
  const tabs: Array<{ slug: string; label: string }> = [];
  if (group && group.children.length > 0) {
    if (group.has_page) {
      tabs.push({ slug: group.slug, label: group.menu_title });
    }
    for (const c of group.children) {
      if (!tabs.some((t) => t.slug === c.slug)) {
        tabs.push({ slug: c.slug, label: c.menu_title });
      }
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="gp-page-header" style={{ marginBottom: 0 }}>
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <h1 className="gp-page-title" style={{ margin: 0 }}>
              {title}
            </h1>
            <Badge tone="success">
              <ShieldCheck size={11} /> SliceVM OCap{moduleSlug ? ` · ${moduleSlug}` : ''}
            </Badge>
          </div>
          <p className="gp-page-subtitle" style={{ marginTop: 4 }}>
            {moduleName} · <span className="gp-mono">{liveUrl || fullTabUrl}</span>
          </p>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
          <Button
            size="sm"
            variant="ghost"
            icon={<ArrowLeft size={14} />}
            onClick={onBackToPlugins}
          >
            Plugins
          </Button>
          <Button
            size="sm"
            variant="secondary"
            icon={<RefreshCw size={13} />}
            onClick={() => setReloadNonce((n) => n + 1)}
          >
            Reload
          </Button>
          <a
            href={liveUrl || fullTabUrl}
            target="_blank"
            rel="noreferrer"
            className="gp-btn gp-btn-secondary gp-btn-sm"
            style={{ display: 'inline-flex', alignItems: 'center', gap: 6, textDecoration: 'none' }}
          >
            <ExternalLink size={13} /> Full Tab
          </a>
        </div>
      </div>

      {tabs.length > 1 && (
        <div className="gp-seg" style={{ alignSelf: 'flex-start', flexWrap: 'wrap' }}>
          {tabs.map((t) => (
            <button
              key={t.slug}
              className={`gp-seg-btn ${t.slug === pageSlug ? 'active' : ''}`}
              onClick={() => onSelectScreen(t.slug)}
            >
              {t.label}
            </button>
          ))}
        </div>
      )}

      <div
        style={{
          position: 'relative',
          border: '1px solid var(--gp-border)',
          borderRadius: 12,
          overflow: 'hidden',
          background: 'var(--gp-surface)',
          boxShadow: '0 1px 3px rgba(0,0,0,0.06)',
        }}
      >
        {loading && (
          <div
            style={{
              position: 'absolute',
              inset: 0,
              zIndex: 2,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: 10,
              background: 'var(--gp-surface)',
              color: 'var(--gp-text-muted)',
              fontSize: 13,
              fontWeight: 500,
              pointerEvents: 'none',
            }}
          >
            <RefreshCw size={14} style={{ animation: 'spin 1s linear infinite' }} />
            Loading {title}…
          </div>
        )}
        <iframe
          key={iframeSrc}
          src={iframeSrc}
          title={title}
          onLoad={() => setLoading(false)}
          style={{
            width: '100%',
            height: iframeHeight,
            border: 'none',
            display: 'block',
            background: 'var(--gp-surface)',
          }}
        />
      </div>
    </div>
  );
}
