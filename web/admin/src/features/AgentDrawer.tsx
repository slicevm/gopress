import {
  Bot,
  CloudDownload,
  FileEdit,
  History,
  Lock,
  Send,
  Shield,
  Sparkles,
  Wrench,
  X,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { AgentMode, AuditEntry, PendingApproval, PostItem, ToolTrace } from '../api/types';
import { DiffCard } from '../design-system/patterns/DiffCard';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';

interface ChatMessage {
  id: number;
  role: 'user' | 'assistant';
  text: string;
  provider?: string;
  tools?: ToolTrace[];
  approvals?: PendingApproval[];
}

const MODE_META: Record<
  AgentMode,
  { label: string; scope: string; placeholder: string; prompts: string[] }
> = {
  importer: {
    label: 'Mode 1 · Site Importer',
    scope: 'FTP / SFTP / DB Vault + Transpiler',
    placeholder: 'Ask to inspect inventory, sync theme/plugins, or run transpiler...',
    prompts: ['Inspect connected site inventory', 'Sync themes & plugins into staging', 'Run compatibility report'],
  },
  editor: {
    label: 'Mode 2 · Content Editor',
    scope: 'Strictly scoped to edit_posts (zero ops access)',
    placeholder: 'Draft a post, rewrite blocks, or suggest ACF metadata...',
    prompts: ['Suggest ACF subtitle & reading time', 'Draft a Gutenberg FAQ section', 'Search existing posts'],
  },
  admin: {
    label: 'Mode 3 · Site Admin',
    scope: 'manage_options + Human-in-the-Loop (HITL) Gates',
    placeholder: 'Inspect SliceVM health, audit plugins, or propose setting changes...',
    prompts: ['Run SliceVM health & X-Ray check', 'Propose updating site tagline', 'List active plugins & shortcodes'],
  },
};

export function AgentDrawer({
  mode,
  onModeChange,
  activePost,
  onClose,
  onToast,
  onRefreshBoot,
}: {
  mode: AgentMode;
  onModeChange: (m: AgentMode) => void;
  activePost: PostItem | null;
  onClose: () => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [subTab, setSubTab] = useState<'chat' | 'audit'>('chat');
  const [messages, setMessages] = useState<Record<AgentMode, ChatMessage[]>>({
    importer: [
      {
        id: 1,
        role: 'assistant',
        text: 'Connect an existing WordPress site via SFTP, FTP, or Local Path below. Credentials stay strictly inside GoPress volatile memory (30m TTL) and are never sent to the LLM.',
      },
    ],
    editor: [
      {
        id: 2,
        role: 'assistant',
        text: 'Editor Mode is active. I can inspect posts, search your content, and propose Gutenberg blocks or ACF metadata edits as Accept/Reject cards.',
      },
    ],
    admin: [
      {
        id: 3,
        role: 'assistant',
        text: 'Admin Mode is active. I can inspect SliceVM telemetry, transpiler X-Ray diagnostics, and propose settings/theme/plugin changes gated behind HITL approval cards.',
      },
    ],
  });
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [resolvedApprovals, setResolvedApprovals] = useState<Record<string, 'approved' | 'rejected'>>({});
  const [busyApproval, setBusyApproval] = useState<string | null>(null);
  const [audit, setAudit] = useState<AuditEntry[]>([]);

  // Mode 1 Importer Vault Session state
  const [jobId, setJobId] = useState('');
  const [showVaultForm, setShowVaultForm] = useState(true);
  const [proto, setProto] = useState<'sftp' | 'ftp' | 'local'>('sftp');
  const [ftpHost, setFtpHost] = useState('');
  const [ftpPort, setFtpPort] = useState('22');
  const [ftpUser, setFtpUser] = useState('');
  const [ftpPass, setFtpPass] = useState('');
  const [remotePath, setRemotePath] = useState('/var/www/html');
  const [dbHost, setDbHost] = useState('');
  const [dbName, setDbName] = useState('wordpress');
  const [dbUser, setDbUser] = useState('');
  const [dbPass, setDbPass] = useState('');

  useEffect(() => {
    if (subTab === 'audit') {
      api.getAgentAudit().then(setAudit).catch(() => {});
    }
  }, [subTab]);

  async function createVaultSession(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await api.createImportSession({
        protocol: proto,
        ftp_host: ftpHost,
        ftp_port: Number(ftpPort) || (proto === 'sftp' ? 22 : 21),
        ftp_user: ftpUser,
        ftp_pass: ftpPass,
        remote_wp_path: remotePath,
        db_host: dbHost,
        db_port: 3306,
        db_user: dbUser,
        db_pass: dbPass,
        db_name: dbName,
      });
      setJobId(res.job_id);
      setShowVaultForm(false);
      setFtpPass('');
      setDbPass('');
      onToast('success', `Vault session ${res.job_id} created in ephemeral memory`);
      setMessages((prev) => ({
        ...prev,
        importer: [
          ...prev.importer,
          {
            id: Date.now(),
            role: 'assistant',
            text: `Vaulted ephemeral ${res.protocol.toUpperCase()} session **${res.job_id}**. Click "Inspect connected site inventory" below to discover themes, plugins, and PHP compatibility.`,
          },
        ],
      }));
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  async function sendPrompt(text: string) {
    const trimmed = text.trim();
    if (!trimmed || sending) return;
    setInput('');
    const userMsg: ChatMessage = { id: Date.now(), role: 'user', text: trimmed };
    setMessages((prev) => ({ ...prev, [mode]: [...prev[mode], userMsg] }));
    setSending(true);
    try {
      const ctx: Record<string, unknown> = {};
      if (mode === 'importer' && jobId) ctx.job_id = jobId;
      if (mode === 'editor' && activePost && activePost.id > 0) {
        ctx.post_id = activePost.id;
        ctx.post_title = activePost.title;
      }
      const res = await api.agentChat(mode, trimmed, ctx);
      const botMsg: ChatMessage = {
        id: Date.now() + 1,
        role: 'assistant',
        text: res.reply,
        provider: res.provider,
        tools: res.tools_used,
        approvals: res.approvals,
      };
      setMessages((prev) => ({ ...prev, [mode]: [...prev[mode], botMsg] }));
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSending(false);
    }
  }

  async function handleApproval(id: string, decision: 'approve' | 'reject') {
    setBusyApproval(id);
    try {
      const res = await api.agentApprove(id, decision);
      setResolvedApprovals((prev) => ({ ...prev, [id]: decision === 'approve' ? 'approved' : 'rejected' }));
      onToast('success', res.summary || `Proposal ${decision}d`);
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setBusyApproval(null);
    }
  }

  const meta = MODE_META[mode];
  const curMessages = messages[mode];

  return (
    <aside className="gp-copilot" aria-label="GoPress AI Agent">
      {/* Header */}
      <div
        style={{
          padding: '12px 14px',
          borderBottom: '1px solid var(--gp-border)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 8,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <div
            style={{
              width: 30,
              height: 30,
              borderRadius: 8,
              background: 'linear-gradient(135deg, #3858e9, #7c3aed)',
              color: '#fff',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <Bot size={16} />
          </div>
          <div>
            <div style={{ fontWeight: 700, fontSize: 13.5 }}>GoPress AI Agent</div>
            <div style={{ fontSize: 11, color: 'var(--gp-text-muted)' }}>{meta.scope}</div>
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <button
            onClick={() => setSubTab(subTab === 'chat' ? 'audit' : 'chat')}
            title="View Redacted Agent Audit Log"
            style={{
              height: 28,
              padding: '0 8px',
              borderRadius: 7,
              border: '1px solid var(--gp-border)',
              background: subTab === 'audit' ? 'var(--gp-primary-soft)' : 'var(--gp-surface-subtle)',
              color: subTab === 'audit' ? 'var(--gp-primary)' : 'var(--gp-text-secondary)',
              cursor: 'pointer',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 4,
              fontSize: 11.5,
              fontWeight: 600,
            }}
          >
            <History size={12} /> Audit
          </button>
          <button
            onClick={onClose}
            style={{
              width: 28,
              height: 28,
              borderRadius: 7,
              border: '1px solid var(--gp-border)',
              background: 'var(--gp-surface-subtle)',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <X size={14} />
          </button>
        </div>
      </div>

      {/* 3-Mode Selector */}
      <div style={{ padding: '10px 12px', borderBottom: '1px solid var(--gp-border)', background: 'var(--gp-surface-subtle)' }}>
        <div className="gp-seg" style={{ width: '100%', display: 'grid', gridTemplateColumns: '1fr 1fr 1fr' }}>
          <button
            className={`gp-seg-btn ${mode === 'importer' ? 'active' : ''}`}
            style={{ justifyContent: 'center' }}
            onClick={() => {
              onModeChange('importer');
              setSubTab('chat');
            }}
          >
            <CloudDownload size={13} /> Importer
          </button>
          <button
            className={`gp-seg-btn ${mode === 'editor' ? 'active' : ''}`}
            style={{ justifyContent: 'center' }}
            onClick={() => {
              onModeChange('editor');
              setSubTab('chat');
            }}
          >
            <FileEdit size={13} /> Editor
          </button>
          <button
            className={`gp-seg-btn ${mode === 'admin' ? 'active' : ''}`}
            style={{ justifyContent: 'center' }}
            onClick={() => {
              onModeChange('admin');
              setSubTab('chat');
            }}
          >
            <Shield size={13} /> Admin
          </button>
        </div>
      </div>

      {subTab === 'audit' ? (
        <div style={{ flex: 1, overflowY: 'auto', padding: 14, display: 'flex', flexDirection: 'column', gap: 8 }}>
          <div style={{ fontSize: 12, fontWeight: 700, color: 'var(--gp-text-secondary)' }}>
            Immutable Agent Tool Audit Log (Secrets Redacted)
          </div>
          {audit.length === 0 ? (
            <div style={{ padding: 20, textAlign: 'center', color: 'var(--gp-text-muted)', fontSize: 12.5 }}>
              No tool executions logged yet.
            </div>
          ) : (
            [...audit].reverse().map((entry, idx) => (
              <div
                key={idx}
                style={{
                  border: '1px solid var(--gp-border)',
                  borderRadius: 8,
                  padding: 10,
                  background: 'var(--gp-surface-subtle)',
                  fontSize: 12,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
                  <span className="gp-mono" style={{ fontWeight: 600 }}>{entry.tool}</span>
                  <Badge tone={entry.outcome === 'ok' ? 'success' : entry.outcome === 'blocked' ? 'danger' : 'warning'}>
                    {entry.outcome}
                  </Badge>
                </div>
                <div style={{ color: 'var(--gp-text-secondary)' }}>{entry.summary}</div>
                <div style={{ fontSize: 11, color: 'var(--gp-text-muted)', marginTop: 4 }}>
                  {entry.user_login} · {entry.mode}
                </div>
              </div>
            ))
          )}
        </div>
      ) : (
        <>
          {/* Mode 1 Ephemeral FTP/SFTP + DB Vault Drawer */}
          {mode === 'importer' && (
            <div style={{ padding: 12, borderBottom: '1px solid var(--gp-border)', background: 'var(--gp-surface-subtle)' }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8 }}>
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, fontWeight: 700 }}>
                  <Lock size={12} color="var(--gp-success)" />
                  {jobId ? `Vault Session: ${jobId}` : 'Connect Source WordPress Site'}
                </span>
                <button
                  onClick={() => setShowVaultForm((v) => !v)}
                  style={{ border: 'none', background: 'transparent', color: 'var(--gp-primary)', fontSize: 11.5, fontWeight: 600, cursor: 'pointer' }}
                >
                  {showVaultForm ? 'Hide' : 'Configure'}
                </button>
              </div>

              {showVaultForm && (
                <form onSubmit={createVaultSession} style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                    <select
                      className="gp-select"
                      style={{ padding: '6px 8px', fontSize: 12 }}
                      value={proto}
                      onChange={(e) => {
                        const v = e.target.value as 'sftp' | 'ftp' | 'local';
                        setProto(v);
                        setFtpPort(v === 'sftp' ? '22' : '21');
                        if (v === 'local') setRemotePath('reference/wordpress');
                      }}
                    >
                      <option value="sftp">SFTP (SSH)</option>
                      <option value="ftp">FTP</option>
                      <option value="local">Local WP Path</option>
                    </select>
                    <input
                      className="gp-input"
                      style={{ padding: '6px 8px', fontSize: 12 }}
                      placeholder={proto === 'local' ? 'reference/wordpress' : '/var/www/html'}
                      value={remotePath}
                      onChange={(e) => setRemotePath(e.target.value)}
                    />
                  </div>

                  {proto !== 'local' && (
                    <>
                      <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: 6 }}>
                        <input
                          className="gp-input"
                          style={{ padding: '6px 8px', fontSize: 12 }}
                          placeholder="FTP/SFTP Host"
                          value={ftpHost}
                          onChange={(e) => setFtpHost(e.target.value)}
                        />
                        <input
                          className="gp-input"
                          style={{ padding: '6px 8px', fontSize: 12 }}
                          placeholder="Port"
                          value={ftpPort}
                          onChange={(e) => setFtpPort(e.target.value)}
                        />
                      </div>
                      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                        <input
                          className="gp-input"
                          style={{ padding: '6px 8px', fontSize: 12 }}
                          placeholder="FTP User"
                          value={ftpUser}
                          onChange={(e) => setFtpUser(e.target.value)}
                        />
                        <input
                          className="gp-input"
                          type="password"
                          style={{ padding: '6px 8px', fontSize: 12 }}
                          placeholder="FTP Password"
                          value={ftpPass}
                          onChange={(e) => setFtpPass(e.target.value)}
                        />
                      </div>
                    </>
                  )}

                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                    <input
                      className="gp-input"
                      style={{ padding: '6px 8px', fontSize: 12 }}
                      placeholder="MySQL Host (optional)"
                      value={dbHost}
                      onChange={(e) => setDbHost(e.target.value)}
                    />
                    <input
                      className="gp-input"
                      style={{ padding: '6px 8px', fontSize: 12 }}
                      placeholder="DB Name"
                      value={dbName}
                      onChange={(e) => setDbName(e.target.value)}
                    />
                  </div>
                  {dbHost && (
                    <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                      <input
                        className="gp-input"
                        style={{ padding: '6px 8px', fontSize: 12 }}
                        placeholder="DB User"
                        value={dbUser}
                        onChange={(e) => setDbUser(e.target.value)}
                      />
                      <input
                        className="gp-input"
                        type="password"
                        style={{ padding: '6px 8px', fontSize: 12 }}
                        placeholder="DB Password"
                        value={dbPass}
                        onChange={(e) => setDbPass(e.target.value)}
                      />
                    </div>
                  )}

                  <Button size="sm" variant="primary" type="submit" icon={<Lock size={12} />}>
                    Vault Credentials & Start Session
                  </Button>
                </form>
              )}
            </div>
          )}

          {/* Mode 2 Active Post Context Banner */}
          {mode === 'editor' && activePost && activePost.id > 0 && (
            <div
              style={{
                padding: '8px 14px',
                borderBottom: '1px solid var(--gp-border)',
                background: 'var(--gp-primary-soft)',
                fontSize: 12,
                color: 'var(--gp-primary)',
                fontWeight: 600,
                display: 'flex',
                alignItems: 'center',
                gap: 6,
              }}
            >
              <Sparkles size={13} /> Context: Post #{activePost.id} — {activePost.title}
            </div>
          )}

          {/* Messages Stream */}
          <div style={{ flex: 1, overflowY: 'auto', padding: 14, display: 'flex', flexDirection: 'column', gap: 12 }}>
            {curMessages.map((m) => (
              <div
                key={m.id}
                style={{
                  alignSelf: m.role === 'user' ? 'flex-end' : 'stretch',
                  maxWidth: m.role === 'user' ? '85%' : '100%',
                  background: m.role === 'user' ? 'var(--gp-primary)' : 'var(--gp-surface-subtle)',
                  color: m.role === 'user' ? '#fff' : 'var(--gp-text)',
                  border: m.role === 'user' ? 'none' : '1px solid var(--gp-border)',
                  borderRadius: 11,
                  padding: '10px 12px',
                  fontSize: 13,
                  lineHeight: 1.5,
                  whiteSpace: 'pre-wrap',
                }}
              >
                <div>
                  {m.text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).map((part, idx) => {
                    if (part.startsWith('**') && part.endsWith('**')) {
                      return <strong key={idx}>{part.slice(2, -2)}</strong>;
                    }
                    if (part.startsWith('`') && part.endsWith('`')) {
                      return (
                        <code
                          key={idx}
                          className="gp-mono"
                          style={{
                            fontSize: 11.5,
                            padding: '1px 4px',
                            borderRadius: 4,
                            background: 'rgba(148,163,184,0.18)',
                          }}
                        >
                          {part.slice(1, -1)}
                        </code>
                      );
                    }
                    return <span key={idx}>{part}</span>;
                  })}
                </div>

                {m.tools && m.tools.length > 0 && (
                  <div style={{ marginTop: 8, display: 'flex', flexDirection: 'column', gap: 4 }}>
                    {m.tools.map((t, i) => (
                      <div
                        key={i}
                        style={{
                          display: 'flex',
                          alignItems: 'center',
                          gap: 6,
                          fontSize: 11.5,
                          padding: '4px 8px',
                          borderRadius: 6,
                          background: 'var(--gp-surface)',
                          border: '1px solid var(--gp-border)',
                        }}
                      >
                        <Wrench size={11} color="var(--gp-primary)" />
                        <span className="gp-mono" style={{ fontWeight: 600 }}>{t.tool}</span>
                        <span style={{ color: 'var(--gp-text-muted)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {t.summary}
                        </span>
                      </div>
                    ))}
                  </div>
                )}

                {m.approvals &&
                  m.approvals.map((ap) => (
                    <DiffCard
                      key={ap.id}
                      approval={ap}
                      resolved={resolvedApprovals[ap.id]}
                      busy={busyApproval === ap.id}
                      onDecision={handleApproval}
                    />
                  ))}

                {m.provider && (
                  <div style={{ marginTop: 6, fontSize: 10.5, color: 'var(--gp-text-muted)' }}>
                    via {m.provider}
                  </div>
                )}
              </div>
            ))}
          </div>

          {/* Suggested Prompts + Input Composer */}
          <div style={{ padding: 12, borderTop: '1px solid var(--gp-border)', background: 'var(--gp-surface)' }}>
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginBottom: 8 }}>
              {meta.prompts.map((p) => (
                <button
                  key={p}
                  type="button"
                  onClick={() => sendPrompt(p)}
                  style={{
                    fontSize: 11,
                    padding: '4px 8px',
                    borderRadius: 999,
                    border: '1px solid var(--gp-border)',
                    background: 'var(--gp-surface-subtle)',
                    color: 'var(--gp-text-secondary)',
                    cursor: 'pointer',
                  }}
                >
                  {p}
                </button>
              ))}
            </div>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                sendPrompt(input);
              }}
              style={{ display: 'flex', gap: 8 }}
            >
              <input
                className="gp-input"
                placeholder={meta.placeholder}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                disabled={sending}
              />
              <Button variant="primary" type="submit" disabled={sending || !input.trim()} icon={<Send size={14} />} />
            </form>
          </div>
        </>
      )}
    </aside>
  );
}
