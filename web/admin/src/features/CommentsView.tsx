import { Check, Clock, ShieldAlert, Trash2 } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';
import { api } from '../api/client';
import type { CommentItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';

/**
 * Safely renders WordPress comment inline HTML (allowlisted <a>, <strong>, <b>, <em>, <i>, <code>, <br>)
 * as real React nodes without ever using dangerouslySetInnerHTML.
 */
function renderSafeCommentHtml(raw: string): ReactNode {
  if (!raw) return null;
  if (typeof DOMParser === 'undefined') return raw;
  const doc = new DOMParser().parseFromString(`<div>${raw}</div>`, 'text/html');
  const root = doc.body.firstChild;
  if (!root) return raw;

  let keyCounter = 0;
  const walk = (node: Node): ReactNode => {
    if (node.nodeType === Node.TEXT_NODE) {
      return node.textContent;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return null;
    const el = node as HTMLElement;
    const tag = el.tagName.toLowerCase();
    const children = Array.from(el.childNodes).map(walk);
    const k = `cn-${keyCounter++}`;
    if (tag === 'br') return <br key={k} />;
    if (tag === 'strong' || tag === 'b') return <strong key={k}>{children}</strong>;
    if (tag === 'em' || tag === 'i') return <em key={k}>{children}</em>;
    if (tag === 'code') return <code key={k}>{children}</code>;
    if (tag === 'p') return <p key={k} style={{ margin: '0 0 6px' }}>{children}</p>;
    if (tag === 'a') {
      const href = (el.getAttribute('href') || '').trim();
      const safeHref = /^https?:\/\//i.test(href) ? href : '';
      if (safeHref) {
        return (
          <a key={k} href={safeHref} target="_blank" rel="noopener noreferrer">
            {children}
          </a>
        );
      }
    }
    return <span key={k}>{children}</span>;
  };
  return Array.from(root.childNodes).map(walk);
}

export function CommentsView({
  onToast,
  onRefreshBoot,
}: {
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [comments, setComments] = useState<CommentItem[]>([]);

  async function load() {
    try {
      const list = await api.listComments();
      setComments(list || []);
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  useEffect(() => {
    load();
  }, []);

  async function act(id: number, action: 'approve' | 'hold' | 'spam' | 'delete') {
    try {
      await api.moderateComment(id, action);
      onToast('success', `Comment #${id} updated (${action})`);
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Comments</h1>
          <p className="gp-page-subtitle">Moderate discussion threads with Akismet anti-spam protection.</p>
        </div>
      </div>

      <div className="gp-table-wrap">
        <table className="gp-table">
          <thead>
            <tr>
              <th>Author</th>
              <th>Comment</th>
              <th>Status</th>
              <th style={{ textAlign: 'right' }}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {comments.length === 0 ? (
              <tr>
                <td colSpan={4} style={{ textAlign: 'center', padding: 32, color: 'var(--gp-text-muted)' }}>
                  No comments yet.
                </td>
              </tr>
            ) : (
              comments.map((c) => (
                <tr key={c.comment_ID}>
                  <td>
                    <div style={{ fontWeight: 600 }}>{c.comment_author}</div>
                    <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>{c.comment_author_email}</div>
                  </td>
                  <td style={{ maxWidth: 420 }}>
                    <div style={{ lineHeight: 1.5 }}>{renderSafeCommentHtml(c.comment_content)}</div>
                    <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', marginTop: 4 }}>
                      Post #{c.comment_post_ID} · {c.comment_date}
                    </div>
                  </td>
                  <td>
                    <Badge
                      tone={
                        c.comment_approved === '1' ? 'success' : c.comment_approved === 'spam' ? 'danger' : 'warning'
                      }
                    >
                      {c.comment_approved === '1' ? 'Approved' : c.comment_approved === 'spam' ? 'Spam' : 'Pending'}
                    </Badge>
                  </td>
                  <td style={{ textAlign: 'right' }}>
                    <div style={{ display: 'inline-flex', gap: 6 }}>
                      {c.comment_approved !== '1' && (
                        <Button size="sm" variant="secondary" icon={<Check size={12} />} onClick={() => act(c.comment_ID, 'approve')}>
                          Approve
                        </Button>
                      )}
                      <Button size="sm" variant="ghost" icon={<Clock size={12} />} onClick={() => act(c.comment_ID, 'hold')}>
                        Hold
                      </Button>
                      <Button size="sm" variant="ghost" icon={<ShieldAlert size={12} />} onClick={() => act(c.comment_ID, 'spam')}>
                        Spam
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`Delete comment #${c.comment_ID}`}
                        icon={<Trash2 size={12} />}
                        onClick={() => act(c.comment_ID, 'delete')}
                      />
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
