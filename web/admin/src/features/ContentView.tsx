import {
  Bot,
  ExternalLink,
  History,
  Kanban,
  List,
  Plus,
  Save,
  Search,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { PostItem, RevisionItem } from '../api/types';
import { KanbanBoard } from '../design-system/patterns/KanbanBoard';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { Drawer } from '../design-system/primitives/Drawer';

export function ContentView({
  postType,
  onToast,
  onRefreshBoot,
  onAskEditorAI,
  onActivePostChange,
}: {
  postType: 'post' | 'page';
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
  onAskEditorAI: (post: PostItem) => void;
  onActivePostChange: (post: PostItem | null) => void;
}) {
  const [posts, setPosts] = useState<PostItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [viewMode, setViewMode] = useState<'table' | 'board'>(postType === 'post' ? 'board' : 'table');
  const [statusFilter, setStatusFilter] = useState('any');
  const [search, setSearch] = useState('');

  // Slide-over Inspector & Block Editor Drawer state
  const [editing, setEditing] = useState<PostItem | null>(null);
  const [isNew, setIsNew] = useState(false);
  const [drawerTab, setDrawerTab] = useState<'editor' | 'acf' | 'revisions'>('editor');
  const [revisions, setRevisions] = useState<RevisionItem[]>([]);
  const [saving, setSaving] = useState(false);

  async function load() {
    setLoading(true);
    try {
      const list = await api.listPosts(postType, statusFilter, search);
      setPosts(list || []);
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    load();
  }, [postType, statusFilter]);

  function openNew() {
    const fresh: PostItem = {
      id: 0,
      title: '',
      slug: '',
      content: '<!-- wp:paragraph -->\n<p></p>\n<!-- /wp:paragraph -->',
      excerpt: '',
      status: 'draft',
      post_type: postType,
      date: '',
      modified: '',
      url: '',
      meta: { article_subtitle: '', reading_minutes: '4' },
    };
    setIsNew(true);
    setDrawerTab('editor');
    setRevisions([]);
    setEditing(fresh);
    onActivePostChange(fresh);
  }

  function openExisting(p: PostItem) {
    setIsNew(false);
    setDrawerTab('editor');
    setEditing({ ...p, meta: { ...p.meta } });
    onActivePostChange(p);
    api.getRevisions(p.id).then(setRevisions).catch(() => setRevisions([]));
  }

  async function handleSave() {
    if (!editing) return;
    setSaving(true);
    try {
      if (isNew) {
        const created = await api.createPost(editing);
        onToast('success', `${postType === 'page' ? 'Page' : 'Post'} created`);
        setEditing(created);
        setIsNew(false);
        onActivePostChange(created);
      } else {
        const updated = await api.updatePost(editing.id, editing);
        onToast('success', 'Saved (WordPress revision snapshot archived)');
        setEditing(updated);
        onActivePostChange(updated);
        api.getRevisions(updated.id).then(setRevisions).catch(() => {});
      }
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function handleMoveStatus(p: PostItem, nextStatus: string) {
    try {
      await api.updatePost(p.id, { status: nextStatus });
      onToast('success', `Moved "${p.title}" to ${nextStatus}`);
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  async function handleTrash(p: PostItem) {
    try {
      await api.trashPost(p.id);
      onToast('success', `Moved "${p.title}" to Trash`);
      if (editing?.id === p.id) {
        setEditing(null);
        onActivePostChange(null);
      }
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  function insertBlock(block: 'h2' | 'paragraph' | 'quote' | 'cf7') {
    if (!editing) return;
    const snippets = {
      h2: '\n<!-- wp:heading -->\n<h2>Section Heading</h2>\n<!-- /wp:heading -->\n',
      paragraph: '\n<!-- wp:paragraph -->\n<p>New paragraph block...</p>\n<!-- /wp:paragraph -->\n',
      quote: '\n<!-- wp:quote -->\n<blockquote class="wp-block-quote"><p>Pull quote text...</p></blockquote>\n<!-- /wp:quote -->\n',
      cf7: '\n<!-- wp:shortcode -->\n[contact-form-7 title="Contact form 1"]\n<!-- /wp:shortcode -->\n',
    };
    setEditing({ ...editing, content: editing.content + snippets[block] });
  }

  const label = postType === 'page' ? 'Pages' : 'Posts';

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">{label}</h1>
          <p className="gp-page-subtitle">
            Manage WordPress {label.toLowerCase()}, Gutenberg blocks, ACF custom fields, and revisions.
          </p>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <div className="gp-seg">
            <button
              className={`gp-seg-btn ${viewMode === 'board' ? 'active' : ''}`}
              onClick={() => setViewMode('board')}
            >
              <Kanban size={14} /> Board
            </button>
            <button
              className={`gp-seg-btn ${viewMode === 'table' ? 'active' : ''}`}
              onClick={() => setViewMode('table')}
            >
              <List size={14} /> Table
            </button>
          </div>
          <Button variant="primary" icon={<Plus size={15} />} onClick={openNew}>
            New {postType === 'page' ? 'Page' : 'Post'}
          </Button>
        </div>
      </div>

      {/* Filter & Search Bar */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          marginBottom: 16,
          flexWrap: 'wrap',
        }}
      >
        <div className="gp-seg">
          {['any', 'publish', 'draft', 'pending'].map((st) => (
            <button
              key={st}
              className={`gp-seg-btn ${statusFilter === st ? 'active' : ''}`}
              onClick={() => setStatusFilter(st)}
            >
              {st === 'any' ? 'All' : st.charAt(0).toUpperCase() + st.slice(1)}
            </button>
          ))}
        </div>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            load();
          }}
          style={{ display: 'flex', gap: 8, width: 280 }}
        >
          <div style={{ position: 'relative', flex: 1 }}>
            <Search
              size={14}
              style={{ position: 'absolute', left: 10, top: 10, color: 'var(--gp-text-muted)' }}
            />
            <input
              className="gp-input"
              style={{ paddingLeft: 30 }}
              placeholder={`Search ${label.toLowerCase()}...`}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <Button size="sm" type="submit">
            Find
          </Button>
        </form>
      </div>

      {loading ? (
        <div style={{ padding: 40, textAlign: 'center', color: 'var(--gp-text-muted)' }}>
          Loading {label.toLowerCase()}...
        </div>
      ) : viewMode === 'board' ? (
        <KanbanBoard posts={posts} onSelect={openExisting} onMoveStatus={handleMoveStatus} />
      ) : (
        <div className="gp-table-wrap">
          <table className="gp-table">
            <thead>
              <tr>
                <th>Title</th>
                <th>Status</th>
                <th>ACF Metadata</th>
                <th>Updated</th>
                <th style={{ textAlign: 'right' }}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {posts.map((p) => (
                <tr key={p.id} style={{ cursor: 'pointer' }} onClick={() => openExisting(p)}>
                  <td>
                    <div style={{ fontWeight: 600 }}>{p.title || '(Untitled)'}</div>
                    <div className="gp-mono" style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>
                      {p.url}
                    </div>
                  </td>
                  <td>
                    <Badge tone={p.status === 'publish' ? 'success' : p.status === 'pending' ? 'info' : 'warning'}>
                      {p.status}
                    </Badge>
                  </td>
                  <td>
                    {p.meta?.article_subtitle ? (
                      <div style={{ fontSize: 12, color: 'var(--gp-text-secondary)', maxWidth: 260 }}>
                        <Badge tone="purple"><Sparkles size={10} /> ACF</Badge>{' '}
                        {p.meta.article_subtitle}
                      </div>
                    ) : (
                      <span style={{ color: 'var(--gp-text-muted)', fontSize: 12 }}>—</span>
                    )}
                  </td>
                  <td style={{ fontSize: 12.5, color: 'var(--gp-text-muted)' }}>{p.date?.slice(0, 10)}</td>
                  <td style={{ textAlign: 'right' }} onClick={(e) => e.stopPropagation()}>
                    <div style={{ display: 'inline-flex', gap: 6 }}>
                      <a href={p.url} target="_blank" rel="noreferrer">
                        <Button size="sm" variant="ghost" icon={<ExternalLink size={13} />}>
                          View
                        </Button>
                      </a>
                      <Button size="sm" variant="ghost" icon={<Trash2 size={13} />} onClick={() => handleTrash(p)} />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* Asana-style Slide-Over Inspector & Block Editor Drawer */}
      <Drawer
        open={Boolean(editing)}
        title={isNew ? `New ${postType === 'page' ? 'Page' : 'Post'}` : editing?.title || 'Edit'}
        subtitle={editing && !isNew ? `ID #${editing.id} · ${editing.url}` : 'Gutenberg Blocks + ACF Custom Fields'}
        width={680}
        onClose={() => {
          setEditing(null);
          onActivePostChange(null);
        }}
        headerActions={
          editing && (
            <>
              {!isNew && (
                <Button
                  size="sm"
                  variant="secondary"
                  icon={<Bot size={13} />}
                  onClick={() => onAskEditorAI(editing)}
                >
                  Editor AI
                </Button>
              )}
              <Button size="sm" variant="primary" disabled={saving} icon={<Save size={13} />} onClick={handleSave}>
                {saving ? 'Saving...' : 'Save'}
              </Button>
            </>
          )
        }
      >
        {editing && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            {/* Drawer Sub-Tabs */}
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
                <a href={editing.url} target="_blank" rel="noreferrer" style={{ fontSize: 12.5, display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                  Preview Live <ExternalLink size={12} />
                </a>
              )}
            </div>

            {drawerTab === 'editor' && (
              <>
                <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: 12 }}>
                  <div>
                    <label className="gp-label">Title</label>
                    <input
                      className="gp-input"
                      value={editing.title}
                      onChange={(e) => setEditing({ ...editing, title: e.target.value })}
                      placeholder="Enter title..."
                    />
                  </div>
                  <div>
                    <label className="gp-label">Status</label>
                    <select
                      className="gp-select"
                      value={editing.status}
                      onChange={(e) => setEditing({ ...editing, status: e.target.value })}
                    >
                      <option value="publish">Published</option>
                      <option value="draft">Draft</option>
                      <option value="pending">Pending Review</option>
                      <option value="private">Private</option>
                    </select>
                  </div>
                </div>

                <div>
                  <label className="gp-label">Permalink Slug</label>
                  <input
                    className="gp-input gp-mono"
                    value={editing.slug}
                    onChange={(e) => setEditing({ ...editing, slug: e.target.value })}
                    placeholder="auto-generated-from-title"
                  />
                </div>

                <div>
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 6 }}>
                    <label className="gp-label" style={{ marginBottom: 0 }}>
                      Gutenberg Blocks / HTML
                    </label>
                    <div style={{ display: 'flex', gap: 6 }}>
                      <Button size="sm" variant="secondary" onClick={() => insertBlock('h2')}>+ H2</Button>
                      <Button size="sm" variant="secondary" onClick={() => insertBlock('paragraph')}>+ Paragraph</Button>
                      <Button size="sm" variant="secondary" onClick={() => insertBlock('quote')}>+ Quote</Button>
                      <Button size="sm" variant="secondary" onClick={() => insertBlock('cf7')}>+ CF7 Form</Button>
                    </div>
                  </div>
                  <textarea
                    className="gp-textarea gp-mono"
                    style={{ minHeight: 270, fontSize: 12.5, lineHeight: 1.55 }}
                    value={editing.content}
                    onChange={(e) => setEditing({ ...editing, content: e.target.value })}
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
                      setEditing({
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
                      setEditing({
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
                            setEditing({ ...editing, title: rev.post_title, content: rev.post_content });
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
    </div>
  );
}
