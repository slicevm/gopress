import type {
  AdminMenuGroup,
  AdminMenuItem,
  AdminNavNode,
  AgentChatResponse,
  AgentHarnessesResponse,
  AgentMode,
  AgentStreamEvent,
  AuditEntry,
  BootstrapData,
  CommentItem,
  CustomPostTypeSummary,
  FSEState,
  MediaItem,
  ModuleOCap,
  ModuleSourceView,
  PluginItem,
  PostItem,
  RevisionItem,
  SandboxTelemetry,
  SecurityAuditEvent,
  SettingsData,
  ThemeItem,
  TraceItem,
  UserRow,
} from './types';

let csrfNonce = '';

export function setNonce(nonce: string) {
  csrfNonce = nonce;
}

async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (csrfNonce) {
    headers.set('X-WP-Nonce', csrfNonce);
  }
  if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(`/wp-json/gopress/v1${path}`, {
    ...init,
    credentials: 'same-origin',
    headers,
  });

  if (res.status === 401) {
    window.location.href = `/wp-login.php?redirect_to=${encodeURIComponent(window.location.pathname)}`;
    throw new Error('Authentication required');
  }

  const text = await res.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text };
  }

  if (!res.ok) {
    const errObj = data as { error?: string; message?: string } | null;
    throw new Error(errObj?.error || errObj?.message || `HTTP ${res.status}`);
  }
  return data as T;
}

export const api = {
  async bootstrap(): Promise<BootstrapData> {
    const data = await apiFetch<BootstrapData>('/bootstrap');
    if (data.nonce) setNonce(data.nonce);
    return data;
  },

  listPosts(postType = 'post', status = 'any', search = ''): Promise<PostItem[]> {
    const params = new URLSearchParams({ post_type: postType, status });
    if (search) params.set('search', search);
    return apiFetch<PostItem[]>(`/posts?${params.toString()}`);
  },

  createPost(payload: Partial<PostItem>): Promise<PostItem> {
    return apiFetch<PostItem>('/posts', { method: 'POST', body: JSON.stringify(payload) });
  },

  updatePost(id: number, payload: Partial<PostItem>): Promise<PostItem> {
    return apiFetch<PostItem>(`/posts/${id}`, { method: 'PUT', body: JSON.stringify(payload) });
  },

  trashPost(id: number): Promise<{ id: number; status: string }> {
    return apiFetch(`/posts/${id}`, { method: 'DELETE' });
  },

  getRevisions(id: number): Promise<RevisionItem[]> {
    return apiFetch<RevisionItem[]>(`/posts/${id}/revisions`);
  },

  listComments(): Promise<CommentItem[]> {
    return apiFetch<CommentItem[]>('/comments');
  },

  moderateComment(id: number, action: 'approve' | 'hold' | 'spam' | 'delete'): Promise<unknown> {
    return apiFetch(`/comments/${id}/status`, { method: 'POST', body: JSON.stringify({ action }) });
  },

  listMedia(): Promise<MediaItem[]> {
    return apiFetch<MediaItem[]>('/media');
  },

  uploadMedia(file: File): Promise<MediaItem> {
    const fd = new FormData();
    fd.append('file', file);
    return apiFetch<MediaItem>('/media/upload', { method: 'POST', body: fd });
  },

  listThemes(): Promise<ThemeItem[]> {
    return apiFetch<ThemeItem[]>('/themes');
  },

  activateTheme(slug: string, parent: string): Promise<unknown> {
    return apiFetch('/themes/activate', { method: 'POST', body: JSON.stringify({ slug, parent }) });
  },

  listPlugins(): Promise<PluginItem[]> {
    return apiFetch<PluginItem[]>('/plugins');
  },

  togglePlugin(file: string, active: boolean): Promise<unknown> {
    return apiFetch('/plugins/toggle', { method: 'POST', body: JSON.stringify({ file, active }) });
  },

  listSandboxes(): Promise<SandboxTelemetry[]> {
    return apiFetch<SandboxTelemetry[]>('/sandboxes');
  },

  toggleSandbox(slug: string, entryFile: string, active: boolean): Promise<unknown> {
    return apiFetch('/sandboxes/toggle', {
      method: 'POST',
      body: JSON.stringify({ slug, entry_file: entryFile, active }),
    });
  },

  getSandboxSource(kind: string, slug: string, file = ''): Promise<ModuleSourceView> {
    const params = new URLSearchParams({ kind, slug });
    if (file) params.set('file', file);
    return apiFetch<ModuleSourceView>(`/sandboxes/source?${params.toString()}`);
  },

  updateSandboxPolicy(slug: string, ocap: ModuleOCap): Promise<{ ok: boolean; slug: string; ocap: ModuleOCap }> {
    return apiFetch(`/sandboxes/${encodeURIComponent(slug)}/policy`, {
      method: 'PUT',
      body: JSON.stringify(ocap),
    });
  },

  getSecurityAudit(slug = '', type = ''): Promise<{ events: SecurityAuditEvent[]; counts: Record<string, number> }> {
    const params = new URLSearchParams();
    if (slug) params.set('slug', slug);
    if (type) params.set('type', type);
    const qs = params.toString();
    return apiFetch(`/security/audit${qs ? '?' + qs : ''}`);
  },

  uploadPluginZip(file: File): Promise<{ ok: boolean; duration_ms: number; manifest: { slug: string; name: string } }> {
    const fd = new FormData();
    fd.append('file', file);
    return apiFetch('/plugins/upload', { method: 'POST', body: fd });
  },

  listPluginMenus(): Promise<{
    admin_menus: AdminMenuItem[];
    menu_groups: AdminMenuGroup[];
    custom_post_types: CustomPostTypeSummary[];
    admin_nav: AdminNavNode[];
  }> {
    return apiFetch('/plugin-menus');
  },

  getPluginScreen(page: string): Promise<{ page: string; found?: boolean; title?: string; module_slug?: string; html: string }> {
    return apiFetch(`/plugin-screen?page=${encodeURIComponent(page)}`);
  },

  listUsers(): Promise<UserRow[]> {
    return apiFetch<UserRow[]>('/users');
  },

  getSettings(): Promise<SettingsData> {
    return apiFetch<SettingsData>('/settings');
  },

  saveSettings(payload: Partial<SettingsData> & { ai_api_key?: string }): Promise<SettingsData> {
    return apiFetch<SettingsData>('/settings', { method: 'POST', body: JSON.stringify(payload) });
  },

  getTraces(): Promise<TraceItem[]> {
    return apiFetch<TraceItem[]>('/traces');
  },

  getTranspilerReport(): Promise<Record<string, unknown>> {
    return apiFetch<Record<string, unknown>>('/transpiler-report');
  },

  purgeCache(): Promise<{ ok: boolean }> {
    return apiFetch<{ ok: boolean }>('/cache/purge', { method: 'POST', body: '{}' });
  },

  agentChat(
    mode: AgentMode,
    message: string,
    context: Record<string, unknown> = {},
    sessionId?: string,
    harness?: string,
  ): Promise<AgentChatResponse> {
    return apiFetch<AgentChatResponse>('/agent/chat', {
      method: 'POST',
      body: JSON.stringify({
        mode,
        message,
        context,
        session_id: sessionId || undefined,
        harness: harness || undefined,
      }),
    });
  },

  async agentChatStream(
    mode: AgentMode,
    message: string,
    context: Record<string, unknown>,
    sessionId: string | undefined,
    harness: string | undefined,
    onEvent: (ev: AgentStreamEvent) => void,
  ): Promise<void> {
    const headers = new Headers({ 'Content-Type': 'application/json' });
    if (csrfNonce) headers.set('X-WP-Nonce', csrfNonce);
    const res = await fetch('/wp-json/gopress/v1/agent/stream', {
      method: 'POST',
      credentials: 'same-origin',
      headers,
      body: JSON.stringify({
        mode,
        message,
        context,
        session_id: sessionId || undefined,
        harness: harness || undefined,
      }),
    });
    if (res.status === 401) {
      window.location.href = `/wp-login.php?redirect_to=${encodeURIComponent(window.location.pathname)}`;
      throw new Error('Authentication required');
    }
    if (!res.ok || !res.body) {
      const txt = await res.text();
      throw new Error(txt || `HTTP ${res.status}`);
    }
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const frames = buffer.split('\n\n');
      buffer = frames.pop() || '';
      for (const frame of frames) {
        const dataLine = frame
          .split('\n')
          .filter((l) => l.startsWith('data:'))
          .map((l) => l.slice(5).trim())
          .join('\n');
        if (!dataLine) continue;
        try {
          onEvent(JSON.parse(dataLine) as AgentStreamEvent);
        } catch {
          // Ignore malformed keepalive chunks
        }
      }
    }
  },

  getAgentHarnesses(): Promise<AgentHarnessesResponse> {
    return apiFetch<AgentHarnessesResponse>('/agent/harnesses');
  },

  rollbackAgentStaging(sessionId: string, checkpoint = 'live'): Promise<{ restored_to: string }> {
    return apiFetch('/agent/staging/rollback', {
      method: 'POST',
      body: JSON.stringify({ session_id: sessionId, checkpoint }),
    });
  },

  resetAgentSession(sessionId: string): Promise<{ deleted: boolean; session_id: string }> {
    return apiFetch(`/agent/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' });
  },

  agentApprove(approvalId: string, decision: 'approve' | 'reject'): Promise<{ status: string; summary?: string }> {
    return apiFetch('/agent/approve', {
      method: 'POST',
      body: JSON.stringify({ approval_id: approvalId, decision }),
    });
  },

  createImportSession(payload: Record<string, unknown>): Promise<{ job_id: string; protocol: string; message: string }> {
    return apiFetch('/agent/import/session', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  },

  getAgentAudit(): Promise<AuditEntry[]> {
    return apiFetch<AuditEntry[]>('/agent/audit');
  },

  getFSEState(): Promise<FSEState> {
    return apiFetch<FSEState>('/fse/state');
  },

  saveFSETemplate(payload: { slug: string; kind: string; title: string; content: string }): Promise<{ ok: boolean }> {
    return apiFetch('/fse/template', { method: 'PUT', body: JSON.stringify(payload) });
  },

  resetFSETemplate(slug: string, kind: string): Promise<{ ok: boolean }> {
    return apiFetch(`/fse/template?slug=${encodeURIComponent(slug)}&kind=${encodeURIComponent(kind)}`, {
      method: 'DELETE',
    });
  },

  saveFSEGlobalStyles(globalStyles: Record<string, unknown>): Promise<{ ok: boolean }> {
    return apiFetch('/fse/global-styles', {
      method: 'PUT',
      body: JSON.stringify({ global_styles: globalStyles }),
    });
  },

  previewFSE(content: string, globalStyles?: Record<string, unknown>): Promise<{ html: string; global_css: string }> {
    return apiFetch('/fse/preview', {
      method: 'POST',
      body: JSON.stringify({ content, global_styles: globalStyles }),
    });
  },
};
