import { Bot, ExternalLink, History, Save, Sparkles } from 'lucide-react';
import { useState } from 'react';
import type { PostItem, RevisionItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Drawer } from '../design-system/primitives/Drawer';
import { GutenbergBlockEditor } from './GutenbergBlockEditor';

export function PostEditorDrawer({
  editing,
  isNew,
  postType,
  singularLabel,
  shortcodes = [],
  revisions,
  saving,
  onChange,
  onSave,
  onClose,
  onAskEditorAI,
  onToast,
}: {
  editing: PostItem | null;
  isNew: boolean;
  postType: string;
  singularLabel?: string;
  shortcodes?: string[];
  revisions: RevisionItem[];
  saving: boolean;
  onChange: (next: PostItem) => void;
  onSave: () => void;
  onClose: () => void;
  onAskEditorAI: (post: PostItem) => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
}) {
  const [drawerTab, setDrawerTab] = useState<'editor' | 'acf' | 'revisions'>('editor');

  return (
    <Drawer
      open={Boolean(editing)}
      title={isNew ? `New ${singularLabel || (postType === 'page' ? 'Page' : 'Post')}` : editing?.title || 'Edit'}
      subtitle={editing && !isNew ? `ID #${editing.id} · ${editing.url}` : 'Gutenberg Blocks + ACF Custom Fields'}
      width={680}
      onClose={onClose}
      headerActions={
        editing && (
          <>
            {!isNew && (
              <Button size="sm" variant="secondary" icon={<Bot size={13} />} onClick={() => onAskEditorAI(editing)}>
                Editor AI
              </Button>
            )}
            <Button size="sm" variant="primary" disabled={saving} icon={<Save size={13} />} onClick={onSave}>
              {saving ? 'Saving...' : 'Save'}
            </Button>
          </>
        )
      }
    >
      {editing && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <div className="gp-seg">
              <button
                className={`gp-seg-btn ${drawerTab === 'editor' ? 'active' : ''}`}
                onClick={() => setDrawerTab('editor')}
              >
                Block Editor
              </button>
              <button
                className={`gp-seg-btn ${drawerTab === 'acf' ? 'active' : ''}`}
                onClick={() => setDrawerTab('acf')}
              >
                <Sparkles size={13} /> ACF Fields
              </button>
              {!isNew && (
                <button
                  className={`gp-seg-btn ${drawerTab === 'revisions' ? 'active' : ''}`}
                  onClick={() => setDrawerTab('revisions')}
                >
                  <History size={13} /> Revisions ({revisions.length})
                </button>
              )}
            </div>

            {!isNew && editing.url && (
              <a
                href={editing.url}
                target="_blank"
                rel="noreferrer"
                style={{ fontSize: 12.5, display: 'inline-flex', alignItems: 'center', gap: 4 }}
              >
                Preview Live <ExternalLink size={12} />
              </a>
            )}
          </div>

          {drawerTab === 'editor' && (
            <>
              <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: 12 }}>
                <div>
                  <label className="gp-label" htmlFor="gp-editor-title">Title</label>
                  <input
                    id="gp-editor-title"
                    name="title"
                    className="gp-input"
                    value={editing.title}
                    onChange={(e) => onChange({ ...editing, title: e.target.value })}
                    placeholder="Enter title..."
                  />
                </div>
                <div>
                  <label className="gp-label" htmlFor="gp-editor-status">Status</label>
                  <select
                    id="gp-editor-status"
                    name="status"
                    className="gp-select"
                    value={editing.status}
                    onChange={(e) => onChange({ ...editing, status: e.target.value })}
                  >
                    <option value="publish">Published</option>
                    <option value="draft">Draft</option>
                    <option value="pending">Pending Review</option>
                    <option value="private">Private</option>
                  </select>
                </div>
              </div>

              <div>
                <label className="gp-label" htmlFor="gp-editor-slug">Permalink Slug</label>
                <input
                  id="gp-editor-slug"
                  name="slug"
                  className="gp-input gp-mono"
                  value={editing.slug}
                  onChange={(e) => onChange({ ...editing, slug: e.target.value })}
                  placeholder="auto-generated-from-title"
                />
              </div>

              <div>
                <label className="gp-label" htmlFor="gp-editor-content" style={{ marginBottom: 6 }}>
                  Gutenberg Block Canvas
                </label>
                <GutenbergBlockEditor
                  value={editing.content}
                  onChange={(nextContent) => onChange({ ...editing, content: nextContent })}
                  shortcodes={shortcodes}
                  minHeight={280}
                />
              </div>
            </>
          )}

          {drawerTab === 'acf' && (
            <div
              style={{
                background: 'var(--gp-surface-subtle)',
                border: '1px solid var(--gp-border)',
                borderRadius: 10,
                padding: 16,
                display: 'flex',
                flexDirection: 'column',
                gap: 14,
              }}
            >
              <div>
                <Badge tone="purple">Advanced Custom Fields (ACF Free)</Badge>
                <p style={{ margin: '6px 0 0', fontSize: 12.5, color: 'var(--gp-text-muted)' }}>
                  Values are stored in native <code>wp_postmeta</code> and rendered live on Twenty Twenty-One via SliceVM <code>get_field()</code>.
                </p>
              </div>
              <div>
                <label className="gp-label">Article Subtitle (article_subtitle)</label>
                <input
                  className="gp-input"
                  value={editing.meta?.article_subtitle || ''}
                  onChange={(e) =>
                    onChange({
                      ...editing,
                      meta: { ...editing.meta, article_subtitle: e.target.value },
                    })
                  }
                  placeholder="High-impact summary shown in the ACF card..."
                />
              </div>
              <div>
                <label className="gp-label">Estimated Reading Minutes (reading_minutes)</label>
                <input
                  className="gp-input"
                  type="number"
                  min={1}
                  max={120}
                  value={editing.meta?.reading_minutes || ''}
                  onChange={(e) =>
                    onChange({
                      ...editing,
                      meta: { ...editing.meta, reading_minutes: e.target.value },
                    })
                  }
                />
              </div>
            </div>
          )}

          {drawerTab === 'revisions' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {revisions.length === 0 ? (
                <div style={{ padding: 24, textAlign: 'center', color: 'var(--gp-text-muted)' }}>
                  No revisions yet. Every save automatically creates a native WordPress revision snapshot.
                </div>
              ) : (
                revisions.map((rev) => (
                  <div
                    key={rev.ID}
                    style={{
                      border: '1px solid var(--gp-border)',
                      borderRadius: 9,
                      padding: 12,
                      background: 'var(--gp-surface-subtle)',
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <strong>{rev.post_title}</strong>
                      <Button
                        size="sm"
                        variant="secondary"
                        onClick={() => {
                          onChange({ ...editing, title: rev.post_title, content: rev.post_content });
                          setDrawerTab('editor');
                          onToast('success', 'Loaded revision into editor (click Save to apply)');
                        }}
                      >
                        Restore
                      </Button>
                    </div>
                    <div style={{ fontSize: 11.5, color: 'var(--gp-text-muted)', marginTop: 4 }}>
                      Snapshot #{rev.ID} · {rev.post_date}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      )}
    </Drawer>
  );
}
