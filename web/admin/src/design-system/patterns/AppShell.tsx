import {
  Activity,
  BarChart3,
  Bot,
  Box,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FileText,
  FolderKanban,
  Image,
  Info,
  LayoutDashboard,
  Mail,
  MessageSquare,
  Moon,
  Music,
  Palette,
  Plug,
  Puzzle,
  Search,
  Settings,
  Shield,
  ShieldCheck,
  ShoppingBag,
  ShoppingCart,
  Sun,
  Tag,
  Users,
  Wrench,
} from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type { AdminNavNode, AgentMode, BootstrapData } from '../../api/types';
import { Badge } from '../primitives/Badge';

export type NavSection =
  | 'dashboard'
  | 'posts'
  | 'pages'
  | 'media'
  | 'comments'
  | 'themes'
  | 'plugins'
  | 'users'
  | 'tools'
  | 'settings'
  | `plugin:${string}`
  | `cpt:${string}`;

function renderNavIcon(icon?: string, kind?: string) {
  if (icon && icon.startsWith('data:image/svg+xml')) {
    return (
      <img
        src={icon}
        alt=""
        width={15}
        height={15}
        style={{
          width: 15,
          height: 15,
          flexShrink: 0,
          objectFit: 'contain',
          opacity: 0.9,
          filter: 'brightness(1.2)',
        }}
      />
    );
  }
  switch (icon) {
    case 'dashicons-dashboard':
      return <LayoutDashboard size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-post':
      return <FileText size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-media':
      return <Image size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-page':
      return <FolderKanban size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-comments':
      return <MessageSquare size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-appearance':
      return <Palette size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-plugins':
      return <Plug size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-users':
      return <Users size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-tools':
      return <Wrench size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-admin-settings':
    case 'dashicons-admin-generic':
      return <Settings size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-email':
    case 'dashicons-email-alt':
      return <Mail size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-cart':
      return <ShoppingCart size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-archive':
    case 'dashicons-products':
    case 'dashicons-store':
      return <ShoppingBag size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-tag':
    case 'dashicons-tickets-alt':
      return <Tag size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-chart-bar':
    case 'dashicons-chart-area':
      return <BarChart3 size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-shield':
    case 'dashicons-shield-alt':
      return <Shield size={15} style={{ flexShrink: 0 }} />;
    case 'dashicons-search':
      return <Search size={15} style={{ flexShrink: 0 }} />;
    default:
      if (kind === 'cpt') return <Box size={15} style={{ flexShrink: 0 }} />;
      return <Puzzle size={15} style={{ flexShrink: 0 }} />;
  }
}

function buildFallbackNav(boot: BootstrapData): AdminNavNode[] {
  return [
    { id: 'dashboard', slug: 'index.php', label: 'Dashboard', kind: 'core', section: 'core', position: 2, icon: 'dashicons-dashboard', has_page: true },
    { id: 'posts', slug: 'edit.php', label: 'Posts', kind: 'core', section: 'core', position: 5, icon: 'dashicons-admin-post', badge_count: boot.counts.posts, has_page: true },
    { id: 'media', slug: 'upload.php', label: 'Media', kind: 'core', section: 'core', position: 10, icon: 'dashicons-admin-media', badge_count: boot.counts.media, has_page: true },
    { id: 'pages', slug: 'edit.php?post_type=page', label: 'Pages', kind: 'core', section: 'core', position: 20, icon: 'dashicons-admin-page', badge_count: boot.counts.pages, has_page: true },
    { id: 'comments', slug: 'edit-comments.php', label: 'Comments', kind: 'core', section: 'core', position: 25, icon: 'dashicons-admin-comments', badge_count: boot.counts.comments, has_page: true },
    { id: 'themes', slug: 'themes.php', label: 'Appearance', kind: 'core', section: 'system', position: 60, icon: 'dashicons-admin-appearance', has_page: true },
    { id: 'plugins', slug: 'plugins.php', label: 'Plugins', kind: 'core', section: 'system', position: 65, icon: 'dashicons-admin-plugins', badge_count: boot.active_plugins.length, has_page: true },
    { id: 'users', slug: 'users.php', label: 'Users', kind: 'core', section: 'system', position: 70, icon: 'dashicons-admin-users', has_page: true },
    { id: 'tools', slug: 'tools.php', label: 'Tools', kind: 'core', section: 'system', position: 75, icon: 'dashicons-admin-tools', has_page: true },
    { id: 'settings', slug: 'options-general.php', label: 'Settings', kind: 'core', section: 'system', position: 80, icon: 'dashicons-admin-settings', has_page: true },
  ];
}

export function AppShell({
  boot,
  activeNav,
  onNavigate,
  darkMode,
  onToggleDark,
  copilotOpen,
  onToggleCopilot,
  agentMode,
  onSelectAgentMode,
  onOpenPalette,
  onOpenAbout,
  children,
  copilotPane,
}: {
  boot: BootstrapData;
  activeNav: NavSection;
  onNavigate: (n: NavSection) => void;
  darkMode: boolean;
  onToggleDark: () => void;
  copilotOpen: boolean;
  onToggleCopilot: () => void;
  agentMode: AgentMode;
  onSelectAgentMode: (m: AgentMode) => void;
  onOpenPalette: () => void;
  onOpenAbout: () => void;
  children: ReactNode;
  copilotPane?: ReactNode;
}) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  const navNodes = boot.admin_nav && boot.admin_nav.length > 0 ? boot.admin_nav : buildFallbackNav(boot);
  const coreNodes = navNodes.filter((n) => n.section === 'core');
  const extNodes = navNodes.filter((n) => n.section === 'extensions');
  const sysNodes = navNodes.filter((n) => n.section === 'system');

  const railActive =
    activeNav === 'dashboard'
      ? 'home'
      : activeNav === 'posts' ||
          activeNav === 'pages' ||
          activeNav === 'media' ||
          activeNav === 'comments' ||
          activeNav.startsWith('cpt:')
        ? 'content'
        : activeNav === 'themes' || activeNav === 'plugins' || activeNav.startsWith('plugin:')
          ? 'design'
          : 'system';

  const initials = (boot.user?.display_name || boot.user?.login || 'A')
    .slice(0, 2)
    .toUpperCase();

  function renderNavGroup(nodes: AdminNavNode[]) {
    return nodes.map((node) => {
      const children = node.children || [];
      const hasChildren = children.length > 0;
      const isDirectActive = activeNav === node.id;
      const hasActiveChild = children.some((c) => activeNav === c.id);
      const isOpen = expanded[node.slug] ?? (isDirectActive || hasActiveChild);

      return (
        <div key={node.slug}>
          <div style={{ display: 'flex', alignItems: 'center' }}>
            <button
              className={`gp-nav-item ${isDirectActive || (!isOpen && hasActiveChild) ? 'active' : ''}`}
              style={{ flex: 1, minWidth: 0 }}
              onClick={() => {
                onNavigate(node.id as NavSection);
                if (hasChildren) {
                  setExpanded((prev) => ({ ...prev, [node.slug]: true }));
                }
              }}
              title={node.module_name ? `${node.label} (${node.module_name})` : node.label}
            >
              {renderNavIcon(node.icon, node.kind)}
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {node.label}
              </span>
              {typeof node.badge_count === 'number' && node.badge_count > 0 && (
                <span className="gp-nav-count">{node.badge_count}</span>
              )}
            </button>
            {hasChildren && (
              <button
                type="button"
                aria-label={`Toggle ${node.label} submenu`}
                onClick={() => setExpanded((prev) => ({ ...prev, [node.slug]: !isOpen }))}
                style={{
                  background: 'transparent',
                  border: 'none',
                  color: '#9ca3af',
                  cursor: 'pointer',
                  padding: '4px 6px',
                  display: 'flex',
                  alignItems: 'center',
                }}
              >
                {isOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
              </button>
            )}
          </div>

          {hasChildren && isOpen && (
            <div
              style={{
                paddingLeft: 20,
                marginLeft: 10,
                borderLeft: '1px solid rgba(255,255,255,0.08)',
                display: 'flex',
                flexDirection: 'column',
                gap: 1,
                marginTop: 2,
                marginBottom: 4,
              }}
            >
              {children.map((child) => (
                <button
                  key={`${node.slug}:${child.slug}`}
                  className={`gp-nav-item ${activeNav === child.id ? 'active' : ''}`}
                  style={{ fontSize: 12.25, padding: '5px 10px' }}
                  onClick={() => onNavigate(child.id as NavSection)}
                  title={child.title || child.label}
                >
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {child.label}
                  </span>
                  {typeof child.badge_count === 'number' && child.badge_count > 0 && (
                    <span className="gp-nav-count">{child.badge_count}</span>
                  )}
                </button>
              ))}
            </div>
          )}
        </div>
      );
    });
  }

  return (
    <div className="gp-shell">
      {/* Rail 1: Global Workspace Icon Rail */}
      <nav className="gp-rail" aria-label="Workspace Rail">
        <button
          type="button"
          className="gp-rail-logo"
          title={`About GoPress (${boot.version?.tag || 'v0.1.0'})`}
          aria-label={`About GoPress ${boot.version?.tag || 'v0.1.0'}`}
          onClick={onOpenAbout}
          style={{ border: 'none', cursor: 'pointer' }}
        >
          GP
        </button>

        <button
          className={`gp-rail-btn ${railActive === 'home' ? 'active' : ''}`}
          title="Workspace Overview"
          onClick={() => onNavigate('dashboard')}
        >
          <LayoutDashboard size={19} />
        </button>
        <button
          className={`gp-rail-btn ${railActive === 'content' ? 'active' : ''}`}
          title="Content Studio (Posts, Pages, Media)"
          onClick={() => onNavigate('posts')}
        >
          <FolderKanban size={19} />
        </button>
        <button
          className={`gp-rail-btn ${railActive === 'design' ? 'active' : ''}`}
          title="Appearance & SliceVM Plugins"
          onClick={() => onNavigate('plugins')}
        >
          <Plug size={19} />
        </button>
        <button
          className={`gp-rail-btn ${railActive === 'system' ? 'active' : ''}`}
          title="Users, Tools & Settings"
          onClick={() => onNavigate('settings')}
        >
          <Settings size={19} />
        </button>

        <div style={{ marginTop: 'auto', display: 'flex', flexDirection: 'column', gap: 8 }}>
          <button
            className={`gp-rail-btn ${copilotOpen ? 'active' : ''}`}
            title="Toggle 4-Mode AI Copilot & Coding Harness"
            onClick={onToggleCopilot}
          >
            <Bot size={19} />
          </button>
          <a
            href="/_gopress/"
            target="_blank"
            rel="noreferrer"
            className="gp-rail-btn"
            title="GoPress Parity Showcase & Telemetry"
          >
            <Activity size={18} />
          </a>
        </div>
      </nav>

      {/* Rail 2: WordPress-Canonical Contextual Sidebar */}
      <aside className="gp-sidebar">
        <div className="gp-sidebar-header">
          <div style={{ minWidth: 0 }}>
            <div className="gp-sidebar-title">{boot.site_name || 'GoPress'}</div>
            <div style={{ fontSize: 11, color: 'var(--gp-sidebar-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
              <span style={{ width: 6, height: 6, borderRadius: '50%', background: '#2dd4bf', display: 'inline-block' }} />
              SliceVM OCap Live
            </div>
          </div>
          <a
            href="/"
            target="_blank"
            rel="noreferrer"
            title="Visit Live Site"
            style={{ color: '#9ca3af', display: 'flex' }}
          >
            <ExternalLink size={15} />
          </a>
        </div>

        <div className="gp-sidebar-nav">
          <div className="gp-sidebar-section">Content</div>
          {renderNavGroup(coreNodes)}

          {extNodes.length > 0 && (
            <>
              <div className="gp-sidebar-section">Site & Store</div>
              {renderNavGroup(extNodes)}
            </>
          )}

          <div className="gp-sidebar-section">Administration</div>
          {renderNavGroup(sysNodes)}
        </div>

        <div
          style={{
            padding: '6px 12px',
            borderTop: '1px solid rgba(255,255,255,0.06)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
          }}
        >
          <button
            type="button"
            onClick={onOpenAbout}
            aria-label={`About GoPress ${boot.version?.tag || 'v0.1.0'}`}
            title="View GoPress version & runtime info"
            style={{
              background: 'rgba(255,255,255,0.06)',
              border: '1px solid rgba(255,255,255,0.1)',
              borderRadius: 999,
              padding: '3px 9px',
              color: '#cbd5e1',
              fontSize: 11,
              fontWeight: 600,
              cursor: 'pointer',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 5,
            }}
          >
            <Info size={11} color="#818cf8" />
            <span className="gp-mono">GoPress {boot.version?.tag || 'v0.1.0'}</span>
          </button>
          <span style={{ fontSize: 10.5, color: 'var(--gp-sidebar-muted)' }}>About</span>
        </div>

        <div className="gp-sidebar-footer">
          <div className="gp-avatar">{initials}</div>
          <div style={{ minWidth: 0, flex: 1 }}>
            <div
              style={{
                fontSize: 12.5,
                fontWeight: 600,
                color: '#fff',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {boot.user?.display_name || boot.user?.login}
            </div>
            <div style={{ fontSize: 11, color: 'var(--gp-sidebar-muted)' }}>Administrator</div>
          </div>
          <a
            href="/wp-login.php?action=logout"
            style={{ fontSize: 11.5, color: '#9ca3af' }}
            title="Sign out"
          >
            Sign out
          </a>
        </div>
      </aside>

      {/* Main Workspace Canvas */}
      <div className="gp-main">
        <header className="gp-topbar">
          <button className="gp-search-trigger" onClick={onOpenPalette}>
            <Search size={14} />
            <span>Jump to anything...</span>
            <span className="gp-kbd">⌘K</span>
          </button>

          {boot.dolly_quote && (
            <div className="gp-dolly-pill" title={`Hello Dolly (SliceVM): ${boot.dolly_quote}`}>
              <Music size={12} style={{ flexShrink: 0 }} />
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>
                {boot.dolly_quote}
              </span>
            </div>
          )}

          <div style={{ marginLeft: 'auto', display: 'flex', alignItems: 'center', gap: 10 }}>
            <Badge tone="success">
              <ShieldCheck size={12} /> Zero-Trust
            </Badge>

            <div className="gp-seg" title="4-Mode Built-In AI Agent & Coding Harness">
              {(['importer', 'editor', 'admin', 'developer'] as AgentMode[]).map((m) => (
                <button
                  key={m}
                  className={`gp-seg-btn ${copilotOpen && agentMode === m ? 'active' : ''}`}
                  onClick={() => {
                    onSelectAgentMode(m);
                    if (!copilotOpen) onToggleCopilot();
                  }}
                >
                  {m === 'importer' ? 'Import AI' : m === 'editor' ? 'Editor AI' : m === 'admin' ? 'Admin AI' : 'Dev AI'}
                </button>
              ))}
            </div>

            <button
              onClick={onToggleDark}
              aria-label={darkMode ? 'Switch to Light Workspace' : 'Switch to Full Dark Mode'}
              title={darkMode ? 'Switch to Light Workspace' : 'Switch to Full Dark Mode'}
              style={{
                width: 34,
                height: 34,
                borderRadius: 8,
                border: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
                cursor: 'pointer',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              {darkMode ? <Sun size={15} /> : <Moon size={15} />}
            </button>
          </div>
        </header>

        <main className="gp-content">{children}</main>
      </div>

      {copilotOpen && copilotPane}
    </div>
  );
}
