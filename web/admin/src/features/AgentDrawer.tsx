import {
  Bot,
  CloudDownload,
  Code2,
  FileEdit,
  History,
  RotateCcw,
  Send,
  Shield,
  Sparkles,
  Terminal,
  Wrench,
  X,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { AgentMode, AuditEntry, PendingApproval, PostItem, ToolTrace } from '../api/types';
import { DiffCard } from '../design-system/patterns/DiffCard';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { ImporterVaultForm } from './ImporterVaultForm';
import { RichText } from './RichText';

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
  developer: {
    label: 'Mode 4 · Site Developer Harness',
    scope: 'ACI Coding Tools · Skills · Transpile & HTTP Verify · MCP',
    placeholder: 'Build a plugin, edit theme files, or verify transpilation & routes...',
    prompts: ['Inspect site architecture & repo map', 'Scaffold a custom shortcode plugin', 'Verify live HTTP route /'],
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
    developer: [
      {
        id: 4,
        role: 'assistant',
        text: 'Developer Coding Harness is active (multi-turn session + context compaction + progressive skills + HITL code diffs + SliceVM transpile/HTTP verification). External agents (Claude Code, Codex CLI, Cursor, Antigravity) can also connect directly via MCP at `POST /wp-json/gopress/v1/mcp`.',
      },
    ],
  });
  const [sessionIds, setSessionIds] = useState<Partial<Record<AgentMode, string>>>({});
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [resolvedApprovals, setResolvedApprovals] = useState<Record<string, 'approved' | 'rejected'>>({});
  const [busyApproval, setBusyApproval] = useState<string | null>(null);
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [jobId, setJobId] = useState('');

  useEffect(() => {
    if (subTab === 'audit') {
      api.getAgentAudit().then(setAudit).catch(() => {});
    }
  }, [subTab]);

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
      const res = await api.agentChat(mode, trimmed, ctx, sessionIds[mode]);
      if (res.session_id) {
        setSessionIds((prev) => ({ ...prev, [mode]: res.session_id }));
      }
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

  async function handleResetSession() {
    const sid = sessionIds[mode];
    if (sid) {
      api.resetAgentSession(sid).catch(() => {});
      setSessionIds((prev) => ({ ...prev, [mode]: undefined }));
    }
    setMessages((prev) => ({
      ...prev,
      [mode]: prev[mode].slice(0, 1),
    }));
    onToast('success', 'Started a fresh agent session');
  }

  const meta = MODE_META[mode];
  const curMessages = messages[mode];

  return (
    <aside className="gp-copilot" aria-label="GoPress AI Agent">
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
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0, flex: 1 }}>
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
              flexShrink: 0,
            }}
          >
            <Bot size={16} />
          </div>
          <div style={{ minWidth: 0 }}>
            <div style={{ fontWeight: 700, fontSize: 13.5 }}>GoPress AI Agent</div>
            <div
              title={meta.scope}
              style={{
                fontSize: 11,
                color: 'var(--gp-text-muted)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {meta.scope}
            </div>
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          <button
            onClick={handleResetSession}
            aria-label="Start new AI session"
            title="Start a fresh multi-turn session"
            style={{
              width: 28,
              height: 28,
              borderRadius: 7,
              border: '1px solid var(--gp-border)',
              background: 'var(--gp-surface-subtle)',
              color: 'var(--gp-text-secondary)',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <RotateCcw size={13} />
          </button>
          <button
            onClick={() => setSubTab(subTab === 'chat' ? 'audit' : 'chat')}
            aria-label="Toggle AI Agent Audit Log"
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
            aria-label="Close AI Agent pane"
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

      <div style={{ padding: '10px 12px', borderBottom: '1px solid var(--gp-border)', background: 'var(--gp-surface-subtle)' }}>
        <div className="gp-seg" style={{ width: '100%', display: 'grid', gridTemplateColumns: '1fr 1fr 1fr 1fr' }}>
          <button
            className={`gp-seg-btn ${mode === 'importer' ? 'active' : ''}`}
            style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11.5 }}
            onClick={() => {
              onModeChange('importer');
              setSubTab('chat');
            }}
          >
            <CloudDownload size={12} /> Import
          </button>
          <button
            className={`gp-seg-btn ${mode === 'editor' ? 'active' : ''}`}
            style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11.5 }}
            onClick={() => {
              onModeChange('editor');
              setSubTab('chat');
            }}
          >
            <FileEdit size={12} /> Editor
          </button>
          <button
            className={`gp-seg-btn ${mode === 'admin' ? 'active' : ''}`}
            style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11.5 }}
            onClick={() => {
              onModeChange('admin');
              setSubTab('chat');
            }}
          >
            <Shield size={12} /> Admin
          </button>
          <button
            className={`gp-seg-btn ${mode === 'developer' ? 'active' : ''}`}
            style={{ justifyContent: 'center', padding: '5px 4px', fontSize: 11.5 }}
            onClick={() => {
              onModeChange('developer');
              setSubTab('chat');
            }}
          >
            <Code2 size={12} /> Dev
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
          {mode === 'importer' && (
            <ImporterVaultForm
              jobId={jobId}
              onToast={onToast}
              onSessionCreated={(newJobId, protocol) => {
                setJobId(newJobId);
                onToast('success', `Vault session ${newJobId} created in ephemeral memory`);
                setMessages((prev) => ({
                  ...prev,
                  importer: [
                    ...prev.importer,
                    {
                      id: Date.now(),
                      role: 'assistant',
                      text: `Vaulted ephemeral ${protocol.toUpperCase()} session **${newJobId}**. Click "Inspect connected site inventory" below to discover themes, plugins, and PHP compatibility.`,
                    },
                  ],
                }));
              }}
            />
          )}

          {mode === 'developer' && (
            <div
              style={{
                padding: '7px 14px',
                borderBottom: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
                fontSize: 11.5,
                color: 'var(--gp-text-secondary)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 8,
              }}
            >
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                <Terminal size={12} color="var(--gp-primary)" />
                <span>MCP JSON-RPC:</span>
                <code className="gp-mono" style={{ fontSize: 11, color: 'var(--gp-primary)' }}>/wp-json/gopress/v1/mcp</code>
              </span>
              {sessionIds.developer && (
                <span className="gp-mono" style={{ fontSize: 10.5, color: 'var(--gp-text-muted)' }}>
                  {sessionIds.developer.slice(0, 11)}
                </span>
              )}
            </div>
          )}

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
                <RichText text={m.text} />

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
                aria-label="Ask GoPress AI Agent"
                name="agent_prompt"
                className="gp-input"
                placeholder={meta.placeholder}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                disabled={sending}
              />
              <Button
                variant="primary"
                type="submit"
                aria-label="Send message to AI Agent"
                disabled={sending || !input.trim()}
                icon={<Send size={14} />}
              />
            </form>
          </div>
        </>
      )}
    </aside>
  );
}
