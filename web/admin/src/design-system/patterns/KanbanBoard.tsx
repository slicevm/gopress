import { ArrowLeft, ArrowRight, Clock, Sparkles } from 'lucide-react';
import type { PostItem } from '../../api/types';
import { Badge } from '../primitives/Badge';

const COLUMNS: {
  key: string;
  label: string;
  tone: 'warning' | 'info' | 'success';
  nextStatus?: string;
  nextLabel?: string;
  direction?: 'left' | 'right';
}[] = [
  { key: 'draft', label: 'Drafts', tone: 'warning', nextStatus: 'pending', nextLabel: 'Move to Review', direction: 'right' },
  { key: 'pending', label: 'Pending Review', tone: 'info', nextStatus: 'publish', nextLabel: 'Publish', direction: 'right' },
  { key: 'publish', label: 'Published', tone: 'success', nextStatus: 'draft', nextLabel: 'Unpublish', direction: 'left' },
];

export function KanbanBoard({
  posts,
  onSelect,
  onMoveStatus,
}: {
  posts: PostItem[];
  onSelect: (p: PostItem) => void;
  onMoveStatus: (p: PostItem, nextStatus: string) => void;
}) {
  return (
    <div
      style={{
        display: 'grid',
        gridTemplateColumns: 'repeat(3, minmax(0, 1fr))',
        gap: 14,
        alignItems: 'start',
      }}
    >
      {COLUMNS.map((col) => {
        const items = posts.filter((p) => p.status === col.key);
        return (
          <div
            key={col.key}
            style={{
              background: 'var(--gp-surface-subtle)',
              border: '1px solid var(--gp-border)',
              borderRadius: 'var(--gp-radius-md)',
              padding: 12,
              minHeight: 340,
            }}
          >
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                marginBottom: 12,
                padding: '0 4px',
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <Badge tone={col.tone}>{col.label}</Badge>
              </div>
              <span style={{ fontSize: 12, fontWeight: 700, color: 'var(--gp-text-muted)' }}>
                {items.length}
              </span>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {items.length === 0 ? (
                <div
                  style={{
                    border: '1px dashed var(--gp-border-strong)',
                    borderRadius: 8,
                    padding: '22px 12px',
                    textAlign: 'center',
                    fontSize: 12.5,
                    color: 'var(--gp-text-muted)',
                  }}
                >
                  No {col.label.toLowerCase()} yet
                </div>
              ) : (
                items.map((post) => (
                  <div
                    key={post.id}
                    onClick={() => onSelect(post)}
                    style={{
                      background: 'var(--gp-surface)',
                      border: '1px solid var(--gp-border)',
                      borderRadius: 10,
                      padding: 13,
                      cursor: 'pointer',
                      boxShadow: 'var(--gp-shadow-xs)',
                      transition: 'border-color 120ms ease, transform 120ms ease',
                    }}
                    onMouseEnter={(e) => {
                      e.currentTarget.style.borderColor = 'var(--gp-primary)';
                    }}
                    onMouseLeave={(e) => {
                      e.currentTarget.style.borderColor = 'var(--gp-border)';
                    }}
                  >
                    <div style={{ fontWeight: 650, fontSize: 13.5, color: 'var(--gp-text)', marginBottom: 4 }}>
                      {post.title || '(Untitled)'}
                    </div>
                    {post.meta?.article_subtitle && (
                      <div
                        style={{
                          fontSize: 12,
                          color: 'var(--gp-text-secondary)',
                          marginBottom: 8,
                          display: '-webkit-box',
                          WebkitLineClamp: 2,
                          WebkitBoxOrient: 'vertical',
                          overflow: 'hidden',
                        }}
                      >
                        {post.meta.article_subtitle}
                      </div>
                    )}
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 8,
                        marginTop: 8,
                        paddingTop: 8,
                        borderTop: '1px solid var(--gp-border)',
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 11.5, color: 'var(--gp-text-muted)' }}>
                        {post.meta?.reading_minutes ? (
                          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 3 }}>
                            <Clock size={11} /> {post.meta.reading_minutes}m
                          </span>
                        ) : (
                          <span>#{post.id}</span>
                        )}
                        {post.meta?.article_subtitle && (
                          <Badge tone="purple">
                            <Sparkles size={10} /> ACF
                          </Badge>
                        )}
                      </div>
                      {col.nextStatus && (
                        <button
                          onClick={(e) => {
                            e.stopPropagation();
                            onMoveStatus(post, col.nextStatus!);
                          }}
                          style={{
                            display: 'inline-flex',
                            alignItems: 'center',
                            gap: 4,
                            fontSize: 11.5,
                            fontWeight: 600,
                            color: 'var(--gp-primary)',
                            background: 'var(--gp-primary-soft)',
                            border: 'none',
                            borderRadius: 6,
                            padding: '3px 8px',
                            cursor: 'pointer',
                          }}
                        >
                          {col.direction === 'left' ? (
                            <>
                              <ArrowLeft size={11} /> {col.nextLabel}
                            </>
                          ) : (
                            <>
                              {col.nextLabel} <ArrowRight size={11} />
                            </>
                          )}
                        </button>
                      )}
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
}
