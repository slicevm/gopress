import {
  Activity,
  Bot,
  Box,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FileText,
  FolderKanban,
  Image,
  LayoutDashboard,
  MessageSquare,
  Moon,
  Music,
  Palette,
  Plug,
  Puzzle,
  Search,
  Settings,
  ShieldCheck,
  Sun,
  Users,
} from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type { AgentMode, BootstrapData } from '../../api/types';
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
  | 'settings'
  | `plugin:${string}`
  | `cpt:${string}`;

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
  children: ReactNode;
  copilotPane?: ReactNode;
}) {
  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>({});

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

  const menuGroups = boot.menu_groups || [];
  const customPostTypes = boot.custom_post_types || [];

  const initials = (boot.user?.display_name || boot.user?.login || 'A')
    .slice(0, 2)
    .toUpperCase();

  return (
    <div className="gp-shell">
      {/* Rail 1: Slack-style Global Workspace Icon Rail */}
      <nav className="gp-rail" aria-label="Workspace Rail">
        <div className="gp-rail-logo" title="GoPress 2026">
          GP
        </div>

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
          title="Users & Settings"
          onClick={() => onNavigate('settings')}
        >
          <Settings size={19} />
        </button>

        <div style={{ marginTop: 'auto', display: 'flex', flexDirection: 'column', gap: 8 }}>
          <button
            className={`gp-rail-btn ${copilotOpen ? 'active' : ''}`}
            title="Toggle 3-Mode AI Copilot"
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

      {/* Rail 2: Slack-style Contextual Workspace Sidebar */}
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
          <div className="gp-sidebar-section">Workspace</div>
          <button
            className={`gp-nav-item ${activeNav === 'dashboard' ? 'active' : ''}`}
            onClick={() => onNavigate('dashboard')}
          >
            <LayoutDashboard size={15} />
            Dashboard
          </button>

          <div className="gp-sidebar-section">Content</div>
          <button
            className={`gp-nav-item ${activeNav === 'posts' ? 'active' : ''}`}
            onClick={() => onNavigate('posts')}
          >
            <FileText size={15} />
            Posts
            <span className="gp-nav-count">{boot.counts.posts}</span>
          </button>
          <button
            className={`gp-nav-item ${activeNav === 'pages' ? 'active' : ''}`}
            onClick={() => onNavigate('pages')}
          >
            <FolderKanban size={15} />
            Pages
            <span className="gp-nav-count">{boot.counts.pages}</span>
          </button>
          <button
            className={`gp-nav-item ${activeNav === 'media' ? 'active' : ''}`}
            onClick={() => onNavigate('media')}
          >
            <Image size={15} />
            Media Library
            <span className="gp-nav-count">{boot.counts.media}</span>
          </button>
          <button
            className={`gp-nav-item ${activeNav === 'comments' ? 'active' : ''}`}
            onClick={() => onNavigate('comments')}
          >
            <MessageSquare size={15} />
            Comments
            <span className="gp-nav-count">{boot.counts.comments}</span>
          </button>

          {customPostTypes.map((cpt) => {
            const navKey: NavSection = `cpt:${cpt.name}`;
            return (
              <button
                key={cpt.name}
                className={`gp-nav-item ${activeNav === navKey ? 'active' : ''}`}
                onClick={() => onNavigate(navKey)}
                title={`Custom Post Type: ${cpt.name}`}
              >
                <Box size={15} />
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {cpt.label}
                </span>
                <span className="gp-nav-count">{cpt.count}</span>
              </button>
            );
          })}

          <div className="gp-sidebar-section">Extend & Sandboxes</div>
          <button
            className={`gp-nav-item ${activeNav === 'themes' ? 'active' : ''}`}
            onClick={() => onNavigate('themes')}
          >
            <Palette size={15} />
            Themes
          </button>
          <button
            className={`gp-nav-item ${activeNav === 'plugins' ? 'active' : ''}`}
            onClick={() => onNavigate('plugins')}
          >
            <Plug size={15} />
            Plugins
            <span className="gp-nav-count">{boot.active_plugins.length}</span>
          </button>

          {menuGroups.length > 0 && (
            <>
              <div className="gp-sidebar-section">Plugin Screens</div>
              {menuGroups.map((grp) => {
                const targetSlug = grp.has_page ? grp.slug : grp.children[0]?.slug || grp.slug;
                const grpActive =
                  activeNav === `plugin:${grp.slug}` ||
                  grp.children.some((c) => activeNav === `plugin:${c.slug}`);
                const hasChildren = grp.children.length > 0;
                const isOpen = expandedGroups[grp.slug] ?? grpActive;
                return (
                  <div key={grp.slug}>
                    <div style={{ display: 'flex', alignItems: 'center' }}>
                      <button
                        className={`gp-nav-item ${activeNav === `plugin:${targetSlug}` ? 'active' : ''}`}
                        style={{ flex: 1, minWidth: 0 }}
                        onClick={() => {
                          onNavigate(`plugin:${targetSlug}`);
                          if (hasChildren) {
                            setExpandedGroups((prev) => ({ ...prev, [grp.slug]: true }));
                          }
                        }}
                        title={`${grp.menu_title} (${grp.module_name})`}
                      >
                        <Puzzle size={14} style={{ flexShrink: 0 }} />
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {grp.menu_title}
                        </span>
                      </button>
                      {hasChildren && (
                        <button
                          type="button"
                          aria-label={`Toggle ${grp.menu_title} submenu`}
                          onClick={() =>
                            setExpandedGroups((prev) => ({ ...prev, [grp.slug]: !isOpen }))
                          }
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
                      <div style={{ paddingLeft: 18, display: 'flex', flexDirection: 'column', gap: 1 }}>
                        {grp.children.map((child) => (
                          <button
                            key={`${grp.slug}:${child.slug}`}
                            className={`gp-nav-item ${activeNav === `plugin:${child.slug}` ? 'active' : ''}`}
                            style={{ fontSize: 12, padding: '5px 10px' }}
                            onClick={() => onNavigate(`plugin:${child.slug}`)}
                            title={child.title || child.menu_title}
                          >
                            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                              {child.menu_title}
                            </span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                );
              })}
            </>
          )}

          <div className="gp-sidebar-section">Administration</div>
          <button
            className={`gp-nav-item ${activeNav === 'users' ? 'active' : ''}`}
            onClick={() => onNavigate('users')}
          >
            <Users size={15} />
            Users
          </button>
          <button
            className={`gp-nav-item ${activeNav === 'settings' ? 'active' : ''}`}
            onClick={() => onNavigate('settings')}
          >
            <Settings size={15} />
            Settings & AI
          </button>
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

      {/* Main Asana-style Workspace Canvas */}
      <div className="gp-main">
        <header className="gp-topbar">
          <button className="gp-search-trigger" onClick={onOpenPalette}>
            <Search size={14} />
            <span>Jump to anything...</span>
            <span className="gp-kbd">⌘K</span>
          </button>

          {/* Ambient Hello Dolly Lyric Pill (live from SliceVM transpiled hello.php!) */}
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

            {/* Quick AI Mode Launcher Pill */}
            <div className="gp-seg" title="3-Mode Built-In AI Agent">
              {(['importer', 'editor', 'admin'] as AgentMode[]).map((m) => (
                <button
                  key={m}
                  className={`gp-seg-btn ${copilotOpen && agentMode === m ? 'active' : ''}`}
                  onClick={() => {
                    onSelectAgentMode(m);
                    if (!copilotOpen) onToggleCopilot();
                  }}
                >
                  {m === 'importer' ? 'Import AI' : m === 'editor' ? 'Editor AI' : 'Admin AI'}
                </button>
              ))}
            </div>

            <button
              onClick={onToggleDark}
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

      {/* Docked Slack-style AI Copilot Right Pane */}
      {copilotOpen && copilotPane}
    </div>
  );
}
