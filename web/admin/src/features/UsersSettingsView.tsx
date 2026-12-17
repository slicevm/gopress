import { Bot, KeyRound, Lock, Save, ShieldCheck, Users } from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { SettingsData, UserRow } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Card } from '../design-system/primitives/Card';

export function UsersView({
  onToast,
}: {
  onToast: (tone: 'success' | 'error', text: string) => void;
}) {
  const [users, setUsers] = useState<UserRow[]>([]);

  useEffect(() => {
    api.listUsers().then(setUsers).catch((e) => onToast('error', (e as Error).message));
  }, []);

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Users</h1>
          <p className="gp-page-subtitle">
            WordPress RBAC accounts supporting both legacy phpass and WP 6.8+ <code>$wp$2y$</code> bcrypt hashes.
          </p>
        </div>
      </div>
      <div className="gp-table-wrap">
        <table className="gp-table">
          <thead>
            <tr>
              <th>ID</th>
              <th>Username</th>
              <th>Display Name</th>
              <th>Role</th>
              <th>Email</th>
              <th>Registered</th>
            </tr>
          </thead>
          <tbody>
            {users.map((u) => {
              const roleLabel = (u.role || u.roles?.[0] || 'subscriber')
                .replace(/_/g, ' ')
                .replace(/\b\w/g, (c) => c.toUpperCase());
              return (
                <tr key={u.ID}>
                  <td className="gp-mono">#{u.ID}</td>
                  <td>
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600 }}>
                      <Users size={13} color="var(--gp-primary)" /> {u.user_login}
                    </span>
                  </td>
                  <td>{u.display_name}</td>
                  <td>
                    <Badge tone={roleLabel.toLowerCase() === 'administrator' ? 'purple' : 'neutral'}>
                      {roleLabel}
                    </Badge>
                  </td>
                  <td>{u.user_email}</td>
                  <td style={{ color: 'var(--gp-text-muted)', fontSize: 12.5 }}>{u.user_registered}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function SettingsView({
  onToast,
  onRefreshBoot,
}: {
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [settings, setSettings] = useState<SettingsData | null>(null);
  const [apiKey, setApiKey] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    api.getSettings().then(setSettings).catch((e) => onToast('error', (e as Error).message));
  }, []);

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (!settings) return;
    setSaving(true);
    try {
      const updated = await api.saveSettings({
        blogname: settings.blogname,
        blogdescription: settings.blogdescription,
        posts_per_page: settings.posts_per_page,
        ai_provider: settings.ai_provider,
        ai_base_url: settings.ai_base_url,
        ai_model: settings.ai_model,
        ...(apiKey.trim() ? { ai_api_key: apiKey.trim() } : {}),
      });
      setSettings(updated);
      setApiKey('');
      onToast('success', 'Settings & AI Provider configuration saved');
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  if (!settings) {
    return <div style={{ padding: 32, color: 'var(--gp-text-muted)' }}>Loading settings...</div>;
  }

  return (
    <form onSubmit={handleSave}>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Settings & AI Provider</h1>
          <p className="gp-page-subtitle">
            Manage WordPress core options and configure Anthropic, Gemini, OpenAI, OpenRouter, or Ollama endpoints for the 4-Mode AI Agent.
          </p>
        </div>
        <Button variant="primary" type="submit" disabled={saving} icon={<Save size={14} />}>
          {saving ? 'Saving...' : 'Save Changes'}
        </Button>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(360px, 1fr))', gap: 18 }}>
        <Card title="General WordPress Settings" subtitle="Synced live with WordPress wp_options">
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div>
              <label className="gp-label" htmlFor="gp-set-blogname">Site Title (blogname)</label>
              <input
                id="gp-set-blogname"
                name="blogname"
                className="gp-input"
                value={settings.blogname}
                onChange={(e) => setSettings({ ...settings, blogname: e.target.value })}
              />
            </div>
            <div>
              <label className="gp-label" htmlFor="gp-set-blogdesc">Tagline (blogdescription)</label>
              <input
                id="gp-set-blogdesc"
                name="blogdescription"
                className="gp-input"
                value={settings.blogdescription}
                onChange={(e) => setSettings({ ...settings, blogdescription: e.target.value })}
              />
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
              <div>
                <label className="gp-label" htmlFor="gp-set-ppp">Posts Per Page</label>
                <input
                  id="gp-set-ppp"
                  name="posts_per_page"
                  className="gp-input"
                  value={settings.posts_per_page}
                  onChange={(e) => setSettings({ ...settings, posts_per_page: e.target.value })}
                />
              </div>
              <div>
                <label className="gp-label" htmlFor="gp-set-permalink" style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                  <Lock size={11} /> Permalink Structure (Read-only)
                </label>
                <input
                  id="gp-set-permalink"
                  name="permalink_structure"
                  className="gp-input gp-mono"
                  value={settings.permalink_structure}
                  disabled
                  style={{
                    background: 'var(--gp-surface-subtle)',
                    color: 'var(--gp-text-muted)',
                    cursor: 'not-allowed',
                    opacity: 0.85,
                  }}
                />
              </div>
            </div>
          </div>
        </Card>

        <Card
          title="AI Agent Provider (Anthropic / Gemini / OpenAI / OpenRouter / Ollama)"
          subtitle="Native Anthropic Messages API, Google Gemini API, OpenRouter, OpenAI, and local Ollama"
          actions={
            <Badge tone={settings.ai_api_key_set ? 'success' : 'warning'}>
              <Bot size={11} /> {settings.ai_api_key_set ? 'API Key Configured' : 'Fallback Demo Mode'}
            </Badge>
          }
        >
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div>
              <label className="gp-label" htmlFor="gp-set-ai-url">API Base URL</label>
              <input
                id="gp-set-ai-url"
                name="ai_base_url"
                className="gp-input gp-mono"
                value={settings.ai_base_url}
                onChange={(e) => setSettings({ ...settings, ai_base_url: e.target.value })}
                placeholder="https://openrouter.ai/api/v1"
              />
              <div style={{ display: 'flex', gap: 6, marginTop: 6, flexWrap: 'wrap' }}>
                {[
                  { label: 'Anthropic', provider: 'anthropic', url: 'https://api.anthropic.com', model: 'claude-sonnet-4-5' },
                  { label: 'Gemini', provider: 'gemini', url: 'https://generativelanguage.googleapis.com', model: 'gemini-2.5-flash' },
                  { label: 'OpenRouter', provider: 'openai', url: 'https://openrouter.ai/api/v1', model: 'openai/gpt-4o-mini' },
                  { label: 'OpenAI', provider: 'openai', url: 'https://api.openai.com/v1', model: 'gpt-4o-mini' },
                  { label: 'Ollama', provider: 'ollama', url: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b' },
                ].map((preset) => (
                  <Button
                    key={preset.label}
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={() =>
                      setSettings({
                        ...settings,
                        ai_provider: preset.provider,
                        ai_base_url: preset.url,
                        ai_model: preset.model,
                      })
                    }
                  >
                    {preset.label}
                  </Button>
                ))}
              </div>
            </div>

            <div>
              <label className="gp-label" htmlFor="gp-set-ai-model">Model ID</label>
              <input
                id="gp-set-ai-model"
                name="ai_model"
                className="gp-input gp-mono"
                value={settings.ai_model}
                onChange={(e) => setSettings({ ...settings, ai_model: e.target.value })}
                placeholder="openai/gpt-4o-mini"
              />
            </div>

            <div>
              <label className="gp-label" htmlFor="gp-set-ai-key">
                <KeyRound size={12} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                API Key {settings.ai_api_key_set ? '(leave blank to keep existing key)' : '(or set OPENAI_API_KEY env)'}
              </label>
              <input
                id="gp-set-ai-key"
                name="ai_api_key"
                className="gp-input gp-mono"
                type="password"
                autoComplete="new-password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="sk-or-v1-... or sk-..."
              />
            </div>

            <div style={{ fontSize: 12, color: 'var(--gp-text-muted)', display: 'flex', alignItems: 'center', gap: 6 }}>
              <ShieldCheck size={14} color="var(--gp-success)" />
              API keys are never sent back to the browser and are automatically redacted from agent audit logs.
            </div>
          </div>
        </Card>
      </div>
    </form>
  );
}
