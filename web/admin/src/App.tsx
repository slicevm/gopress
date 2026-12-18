import { useCallback, useEffect, useState } from 'react';
import { api } from './api/client';
import type { AgentMode, BootstrapData, PostItem } from './api/types';
import { AppShell, type NavSection } from './design-system/patterns/AppShell';
import { CommandPalette, type CommandAction } from './design-system/patterns/CommandPalette';
import { ToastStack, type ToastMsg } from './design-system/primitives/Toast';
import { AboutModal } from './features/AboutModal';
import { AgentDrawer } from './features/AgentDrawer';
import { AppearanceView } from './features/AppearanceView';
import { CommentsView } from './features/CommentsView';
import { ContentView } from './features/ContentView';
import { DashboardView } from './features/DashboardView';
import { MediaView } from './features/MediaView';
import { PluginScreenView } from './features/PluginScreenView';
import { PluginsView } from './features/PluginsView';
import { ToolsView } from './features/ToolsView';
import { SettingsView, UsersView } from './features/UsersSettingsView';

export function App() {
  const [boot, setBoot] = useState<BootstrapData | null>(null);
  const [error, setError] = useState('');
  const [activeNav, setActiveNav] = useState<NavSection>('dashboard');
  const [darkMode, setDarkMode] = useState(() => localStorage.getItem('gp_theme') === 'dark');
  const [copilotOpen, setCopilotOpen] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth >= 1440 : false
  );
  const [agentMode, setAgentMode] = useState<AgentMode>('admin');
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [aboutOpen, setAboutOpen] = useState(false);
  const [activePost, setActivePost] = useState<PostItem | null>(null);
  const [toasts, setToasts] = useState<ToastMsg[]>([]);

  const pushToast = useCallback((tone: 'success' | 'error', text: string) => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, tone, text }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 4000);
  }, []);

  const loadBootstrap = useCallback(async () => {
    try {
      const data = await api.bootstrap();
      setBoot(data);
    } catch (err) {
      setError((err as Error).message);
    }
  }, []);

  useEffect(() => {
    loadBootstrap();
  }, [loadBootstrap]);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', darkMode ? 'dark' : 'light');
    localStorage.setItem('gp_theme', darkMode ? 'dark' : 'light');
  }, [darkMode]);

  const navigateFromWpAdminUrl = useCallback((rawUrl: string) => {
    try {
      const u = new URL(rawUrl, window.location.origin);
      const rel = u.pathname.replace(/^\/wp-admin\/?/, '');
      const page = u.searchParams.get('page');
      if (page) {
        const extra = new URLSearchParams(u.searchParams);
        extra.delete('page');
        extra.delete('embedded');
        extra.delete('theme');
        extra.delete('_r');
        const rest = extra.toString();
        const slug = rest ? `${page}&${rest}` : page;
        setActiveNav(`plugin:${slug}${u.hash || ''}` as NavSection);
        return;
      }
      switch (rel) {
        case '':
        case 'index.php':
          setActiveNav('dashboard');
          return;
        case 'upload.php':
          setActiveNav('media');
          return;
        case 'edit-comments.php':
          setActiveNav('comments');
          return;
        case 'themes.php':
          setActiveNav('themes');
          return;
        case 'plugins.php':
          setActiveNav('plugins');
          return;
        case 'users.php':
          setActiveNav('users');
          return;
        case 'tools.php':
          setActiveNav('tools');
          return;
        case 'options-general.php':
          setActiveNav('settings');
          return;
        case 'edit.php':
        case 'post-new.php': {
          const pt = u.searchParams.get('post_type') || 'post';
          if (pt === 'post') setActiveNav('posts');
          else if (pt === 'page') setActiveNav('pages');
          else setActiveNav(`cpt:${pt}` as NavSection);
          return;
        }
        default:
          setActiveNav('dashboard');
      }
    } catch {
      setActiveNav('dashboard');
    }
  }, []);

  useEffect(() => {
    function onMsg(ev: MessageEvent) {
      if (ev.origin !== window.location.origin) return;
      const d = ev.data;
      if (d && d.type === 'gopress-admin-navigate' && typeof d.url === 'string' && d.url) {
        navigateFromWpAdminUrl(d.url);
      }
    }
    window.addEventListener('message', onMsg);
    return () => window.removeEventListener('message', onMsg);
  }, [navigateFromWpAdminUrl]);

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      }
    }
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const commands: CommandAction[] = [
    { id: 'dash', label: 'Go to Dashboard', group: 'Navigate', onSelect: () => setActiveNav('dashboard') },
    { id: 'posts', label: 'Posts (Kanban Board & Table)', group: 'Content', onSelect: () => setActiveNav('posts') },
    { id: 'pages', label: 'Pages', group: 'Content', onSelect: () => setActiveNav('pages') },
    { id: 'media', label: 'Media Library & Upload', group: 'Content', onSelect: () => setActiveNav('media') },
    { id: 'comments', label: 'Comments & Akismet Moderation', group: 'Content', onSelect: () => setActiveNav('comments') },
    { id: 'themes', label: 'Themes & Child Themes', group: 'Extend', onSelect: () => setActiveNav('themes') },
    { id: 'plugins', label: 'Plugins & SliceVM X-Ray', group: 'Extend', onSelect: () => setActiveNav('plugins') },
    { id: 'users', label: 'Users & WordPress Roles', group: 'System', keywords: 'rbac accounts roles', onSelect: () => setActiveNav('users') },
    { id: 'tools', label: 'Tools & WordPress Importer', group: 'System', onSelect: () => setActiveNav('tools') },
    { id: 'settings', label: 'Settings & OpenRouter / OpenAI Key', group: 'System', onSelect: () => setActiveNav('settings') },
    {
      id: 'ai-import',
      label: 'Launch AI Mode 1: Site Importer (FTP + DB)',
      group: 'AI Agent',
      onSelect: () => {
        setAgentMode('importer');
        setCopilotOpen(true);
      },
    },
    {
      id: 'ai-editor',
      label: 'Launch AI Mode 2: Content Editor',
      group: 'AI Agent',
      onSelect: () => {
        setAgentMode('editor');
        setCopilotOpen(true);
      },
    },
    {
      id: 'ai-admin',
      label: 'Launch AI Mode 3: Site Admin',
      group: 'AI Agent',
      onSelect: () => {
        setAgentMode('admin');
        setCopilotOpen(true);
      },
    },
    {
      id: 'ai-dev',
      label: 'Launch AI Mode 4: Site Developer & Coding Harness',
      group: 'AI Agent',
      onSelect: () => {
        setAgentMode('developer');
        setCopilotOpen(true);
      },
    },
    {
      id: 'dark',
      label: darkMode ? 'Switch to Light Workspace' : 'Switch to Full Dark Mode',
      group: 'Appearance',
      onSelect: () => setDarkMode((d) => !d),
    },
    {
      id: 'about',
      label: `About GoPress (${boot?.version?.tag || 'v0.1.0'})`,
      group: 'System',
      keywords: 'version release build runtime info',
      onSelect: () => setAboutOpen(true),
    },
    ...(() => {
      const seenIds = new Set<string>();
      const out: CommandAction[] = [];
      for (const node of boot?.admin_nav || []) {
        if (node.kind !== 'core' && !seenIds.has(node.id)) {
          seenIds.add(node.id);
          out.push({
            id: `nav-${node.slug}`,
            label: node.module_name ? `${node.label} (${node.module_name})` : node.label,
            group: node.kind === 'cpt' ? 'Custom Post Types' : 'Plugin Screens',
            onSelect: () => setActiveNav(node.id as NavSection),
          });
        }
        for (const c of node.children || []) {
          if (c.kind === 'core' || seenIds.has(c.id)) continue;
          seenIds.add(c.id);
          out.push({
            id: `nav-${node.slug}-${c.slug}`,
            label: `${node.label} › ${c.label}`,
            group: c.kind === 'cpt' ? 'Custom Post Types' : 'Plugin Screens',
            onSelect: () => setActiveNav(c.id as NavSection),
          });
        }
      }
      return out;
    })(),
  ];

  if (error) {
    return (
      <div style={{ padding: 48, textAlign: 'center' }}>
        <h2>Unable to load GoPress Admin</h2>
        <p style={{ color: 'var(--gp-text-muted)' }}>{error}</p>
        <a href="/wp-login.php">Sign in at /wp-login.php</a>
      </div>
    );
  }

  if (!boot) {
    return (
      <div
        style={{
          height: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          color: 'var(--gp-text-muted)',
          fontWeight: 600,
        }}
      >
        Booting GoPress Workspace...
      </div>
    );
  }

  return (
    <>
      <AppShell
        boot={boot}
        activeNav={activeNav}
        onNavigate={setActiveNav}
        darkMode={darkMode}
        onToggleDark={() => setDarkMode((d) => !d)}
        copilotOpen={copilotOpen}
        onToggleCopilot={() => setCopilotOpen((v) => !v)}
        agentMode={agentMode}
        onSelectAgentMode={setAgentMode}
        onOpenPalette={() => setPaletteOpen(true)}
        onOpenAbout={() => setAboutOpen(true)}
        copilotPane={
          <AgentDrawer
            mode={agentMode}
            onModeChange={setAgentMode}
            activePost={activePost}
            onClose={() => setCopilotOpen(false)}
            onToast={pushToast}
            onRefreshBoot={loadBootstrap}
          />
        }
      >
        {activeNav === 'dashboard' && (
          <DashboardView
            boot={boot}
            onNavigate={setActiveNav}
            onToast={pushToast}
            onRefreshBoot={loadBootstrap}
          />
        )}
        {(activeNav === 'posts' || activeNav === 'pages' || activeNav.startsWith('cpt:')) && (() => {
          const cptMeta = activeNav.startsWith('cpt:')
            ? boot.custom_post_types?.find((c) => c.name === activeNav.slice(4))
            : undefined;
          return (
            <ContentView
              key={activeNav}
              postType={
                activeNav === 'pages'
                  ? 'page'
                  : activeNav === 'posts'
                    ? 'post'
                    : activeNav.slice(4)
              }
              postTypeLabel={cptMeta?.label}
              postTypeSingularLabel={cptMeta?.singular_name}
              postTypePublic={cptMeta ? cptMeta.public : true}
              shortcodes={boot.shortcodes || []}
              onToast={pushToast}
              onRefreshBoot={loadBootstrap}
              onActivePostChange={setActivePost}
              onAskEditorAI={(post) => {
                setActivePost(post);
                setAgentMode('editor');
                setCopilotOpen(true);
              }}
            />
          );
        })()}
        {activeNav === 'media' && <MediaView onToast={pushToast} onRefreshBoot={loadBootstrap} />}
        {activeNav === 'comments' && <CommentsView onToast={pushToast} onRefreshBoot={loadBootstrap} />}
        {activeNav === 'themes' && (
          <AppearanceView shortcodes={boot.shortcodes || []} onToast={pushToast} onRefreshBoot={loadBootstrap} />
        )}
        {activeNav === 'plugins' && (
          <PluginsView
            adminMenus={boot.admin_menus || []}
            onOpenPluginScreen={(slug) => {
              if (/^(edit|post-new|upload|edit-comments|themes|plugins|users|tools|options-general|index)\.php/i.test(slug)) {
                navigateFromWpAdminUrl(`/wp-admin/${slug}`);
              } else {
                setActiveNav(`plugin:${slug}`);
              }
            }}
            onToast={pushToast}
            onRefreshBoot={loadBootstrap}
          />
        )}
        {activeNav.startsWith('plugin:') && (
          <PluginScreenView
            pageSlug={activeNav.slice(7)}
            menuGroups={boot.menu_groups || []}
            adminMenus={boot.admin_menus || []}
            darkMode={darkMode}
            onSelectScreen={(slug) => {
              if (/^(edit|post-new|upload|edit-comments|themes|plugins|users|tools|options-general|index)\.php/i.test(slug)) {
                navigateFromWpAdminUrl(`/wp-admin/${slug}`);
              } else {
                setActiveNav(`plugin:${slug}`);
              }
            }}
            onBackToPlugins={() => setActiveNav('plugins')}
          />
        )}
        {activeNav === 'users' && <UsersView onToast={pushToast} />}
        {activeNav === 'tools' && (
          <ToolsView
            toolsNode={boot.admin_nav?.find((n) => n.slug === 'tools.php')}
            onNavigate={setActiveNav}
            onLaunchImporter={() => {
              setAgentMode('importer');
              setCopilotOpen(true);
            }}
            onToast={pushToast}
            onRefreshBoot={loadBootstrap}
          />
        )}
        {activeNav === 'settings' && <SettingsView onToast={pushToast} onRefreshBoot={loadBootstrap} />}
      </AppShell>

      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} actions={commands} />
      {aboutOpen && <AboutModal boot={boot} onClose={() => setAboutOpen(false)} onToast={pushToast} />}
      <ToastStack toasts={toasts} onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))} />
    </>
  );
}
