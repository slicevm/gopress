import {
  Bot,
  CheckCircle2,
  CloudDownload,
  Code2,
  Copy,
  Cpu,
  FileEdit,
  History,
  Loader2,
  RotateCcw,
  Send,
  Shield,
  Sparkles,
  Terminal,
  Wrench,
  X,
  XCircle,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type {
  AgentHarnessesResponse,
  AgentMode,
  AuditEntry,
  PendingApproval,
  PostItem,
  ToolTrace,
} from '../api/types';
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
  streaming?: boolean;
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
    label: 'Mode 2 · Content Editor & FSE',
    scope: 'edit_posts · Posts, Taxonomies, Media, theme.json & FSE Templates',
    placeholder: 'Draft posts, inspect FSE theme.json/templates, or browse media...',
    prompts: ['Inspect FSE theme.json & templates', 'List media library attachments', 'Suggest ACF subtitle & reading time'],
  },
  admin: {
    label: 'Mode 3 · Site Admin Ops',
    scope: 'manage_options · X-Ray Traces, Sandboxes, OCap Policies & Caches',
    placeholder: 'Inspect X-Ray traces, sandbox OCap policies, caches, or settings...',
    prompts: ['Run SliceVM health & X-Ray traces', 'Purge PageCache & MemoCache', 'Propose updating site tagline'],
  },
  developer: {
    label: 'Mode 4 · Site Developer Harness',
    scope: 'Staging Sandbox · SliceVM Tests · Atomic Hot-Deploy · ACP & MCP',
    placeholder: 'Build PHP/TS plugins in staging, run SliceVM tests, or edit themes...',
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
        text: 'Editor & FSE Copilot is active (`edit_posts` scope). I can list/create posts & CPTs, manage taxonomies, browse the Media Library, and inspect/edit FSE `theme.json` & block templates via Accept/Reject cards.',
      },
    ],
    admin: [
      {
        id: 3,
        role: 'assistant',
        text: 'Admin Ops Copilot is active (`manage_options` scope). I can inspect X-Ray traces, warm SliceVM sandboxes, users, purge caches, and propose HITL-gated plugin, setting, and OCap capability policy updates.',
      },
    ],
    developer: [
      {
        id: 4,
        role: 'assistant',
        text: 'Developer Coding Harness v2 is active: isolated per-session **Staging Workspace**, **Checkpoint/Rollback**, real **SliceVM MicroVM test runner**, single atomic **Approve & Hot-Deploy** cards, **SSE live streaming**, and pluggable **ACP** (`OpenCode`, `Claude Code`, `Codex`) + full-scope **MCP**.',
      },
    ],
  });
  const [sessionIds, setSessionIds] = useState<Partial<Record<AgentMode, string>>>({});
  const [harnessInfo, setHarnessInfo] = useState<AgentHarnessesResponse | null>(null);
  const [selectedHarness, setSelectedHarness] = useState<string>('native');
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [resolvedApprovals, setResolvedApprovals] = useState<Record<string, 'approved' | 'rejected'>>({});
  const [busyApproval, setBusyApproval] = useState<string | null>(null);
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [jobId, setJobId] = useState('');

  useEffect(() => {
    api.getAgentHarnesses().then(setHarnessInfo).catch(() => {});
  }, []);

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
    const botId = Date.now() + 1;
    const botPlaceholder: ChatMessage = {
      id: botId,
      role: 'assistant',
      text: '',
      streaming: true,
      tools: [],
      approvals: [],
    };
    setMessages((prev) => ({ ...prev, [mode]: [...prev[mode], userMsg, botPlaceholder] }));
    setSending(true);

    const updateBot = (fn: (m: ChatMessage) => ChatMessage) => {
      setMessages((prev) => ({
        ...prev,
        [mode]: prev[mode].map((m) => (m.id === botId ? fn(m) : m)),
      }));
    };

    try {
      const ctx: Record<string, unknown> = {};
      if (mode === 'importer' && jobId) ctx.job_id = jobId;
      if (mode === 'editor' && activePost && activePost.id > 0) {
        ctx.post_id = activePost.id;
        ctx.post_title = activePost.title;
      }

      await api.agentChatStream(mode, trimmed, ctx, sessionIds[mode], selectedHarness, (ev) => {
        if (ev.session_id) {
          setSessionIds((prev) => ({ ...prev, [mode]: ev.session_id }));
        }
        switch (ev.type) {
          case 'session':
            updateBot((m) => ({ ...m, provider: ev.provider || m.provider }));
            break;
          case 'token':
            if (ev.delta) {
              updateBot((m) => ({ ...m, text: m.text + ev.delta }));
            }
            break;
          case 'tool_start':
            if (ev.tool) {
              const started = ev.tool;
              updateBot((m) => ({ ...m, tools: [...(m.tools || []), started] }));
            }
            break;
          case 'tool_done':
          case 'test_result':
            if (ev.tool) {
              const finished = ev.tool;
              updateBot((m) => {
                const list = [...(m.tools || [])];
                const runIdx = list.findIndex((t) => t.tool === finished.tool && t.status === 'running');
                if (runIdx >= 0) list[runIdx] = finished;
                else list.push(finished);
                return { ...m, tools: list };
              });
            }
            break;
          case 'approval_required':
            if (ev.approval) {
              const ap = ev.approval;
              updateBot((m) => {
                const cur = m.approvals || [];
                if (cur.some((a) => a.id === ap.id)) return m;
                return { ...m, approvals: [...cur, ap] };
              });
            }
            break;
          case 'done':
            updateBot((m) => ({
              ...m,
              streaming: false,
              provider: ev.result?.provider || ev.provider || m.provider,
              text: m.text || ev.result?.reply || '',
              tools: m.tools && m.tools.length > 0 ? m.tools : ev.result?.tools_used || [],
              approvals: m.approvals && m.approvals.length > 0 ? m.approvals : ev.result?.approvals || [],
            }));
            break;
          case 'error':
            updateBot((m) => ({
              ...m,
              streaming: false,
              text: m.text ? `${m.text}\n\nError: ${ev.error}` : `Error: ${ev.error}`,
            }));
            onToast('error', ev.error || 'Agent stream error');
            break;
        }
      });
    } catch (err) {
      updateBot((m) => ({
        ...m,
        streaming: false,
        text: m.text || `Error: ${(err as Error).message}`,
      }));
      onToast('error', (err as Error).message);
    } finally {
      updateBot((m) => ({ ...m, streaming: false }));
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

  async function handleRollbackStaging() {
    const sid = sessionIds[mode] || 'default';
    try {
      await api.rollbackAgentStaging(sid, 'live');
      onToast('success', 'Staging workspace rolled back cleanly to live files');
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  async function handleCopyMCPConfig() {
    const snippet = JSON.stringify(
      {
        mcpServers: {
          gopress: harnessInfo?.mcp_stdio || {
            command: 'gopress-mcp',
            args: ['--url', `${window.location.origin}/wp-json/gopress/v1/mcp`],
            env: { GOPRESS_USER: 'admin', GOPRESS_APP_PASSWORD: '<app-password>' },
          },
        },
      },
      null,
      2,
    );
    try {
      await navigator.clipboard.writeText(snippet);
      onToast('success', 'Copied GoPress MCP config JSON for OpenCode / Claude / Codex / Cursor');
    } catch {
      onToast('error', 'Clipboard copy blocked by browser');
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

          {/* Engine Selector + Copy MCP Config Bar */}
          <div
            style={{
              padding: '7px 12px',
              borderBottom: '1px solid var(--gp-border)',
              background: 'var(--gp-surface)',
              fontSize: 11.5,
              color: 'var(--gp-text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 8,
            }}
          >
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, minWidth: 0, flex: 1 }}>
              <Cpu size={12} color="var(--gp-primary)" style={{ flexShrink: 0 }} />
              <select
                aria-label="Select AI Harness Engine"
                value={selectedHarness}
                onChange={(e) => setSelectedHarness(e.target.value)}
                style={{
                  fontSize: 11.5,
                  padding: '3px 6px',
                  borderRadius: 6,
                  border: '1px solid var(--gp-border)',
                  background: 'var(--gp-surface-subtle)',
                  color: 'var(--gp-text)',
                  maxWidth: '100%',
                  flex: 1,
                }}
              >
                {(harnessInfo?.harnesses || [
                  { id: 'native', name: 'GoPress Native Harness', available: true, kind: 'native', description: '' },
                ]).map((h) => (
                  <option key={h.id} value={h.id} disabled={!h.available}>
                    {h.name} {h.available ? '' : '(not installed)'}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="button"
              onClick={handleCopyMCPConfig}
              title="Copy GoPress Full-Scope MCP JSON config for OpenCode, Claude Code, Codex CLI, or Cursor"
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                fontSize: 11,
                fontWeight: 600,
                padding: '3px 7px',
                borderRadius: 6,
                border: '1px solid var(--gp-border)',
                background: 'var(--gp-surface-subtle)',
                color: 'var(--gp-primary)',
                cursor: 'pointer',
                flexShrink: 0,
              }}
            >
              <Terminal size={11} />
              <Copy size={10} /> MCP
            </button>
          </div>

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
                {m.text ? (
                  <RichText text={m.text} />
                ) : m.streaming ? (
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, color: 'var(--gp-text-muted)', fontSize: 12 }}>
                    <Loader2 size={13} className="gp-spin" /> Running harness...
                  </span>
                ) : null}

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
                        {t.status === 'running' ? (
                          <Loader2 size={11} color="var(--gp-primary)" />
                        ) : t.status === 'ok' ? (
                          <CheckCircle2 size={11} color="var(--gp-success)" />
                        ) : t.status === 'error' || t.status === 'blocked' ? (
                          <XCircle size={11} color="var(--gp-danger)" />
                        ) : (
                          <Wrench size={11} color="var(--gp-primary)" />
                        )}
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
                      onRollback={ap.tool === 'stage_promote' ? handleRollbackStaging : undefined}
                    />
                  ))}

                {m.provider && (
                  <div style={{ marginTop: 6, fontSize: 10.5, color: 'var(--gp-text-muted)' }}>
                    via {m.provider} {sessionIds[mode] ? `· ${sessionIds[mode]?.slice(0, 11)}` : ''}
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
