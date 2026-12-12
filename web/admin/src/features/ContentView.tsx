import { ExternalLink, FileText, Kanban, List, Plus, Search, Sparkles, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { PostItem, RevisionItem } from '../api/types';
import { KanbanBoard } from '../design-system/patterns/KanbanBoard';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';
import { singularizeLabel } from '../utils/format';
import { PostEditorDrawer } from './PostEditorDrawer';

export function ContentView({
  postType,
  postTypeLabel,
  postTypeSingularLabel,
  postTypePublic = true,
  shortcodes = [],
  onToast,
  onRefreshBoot,
  onAskEditorAI,
  onActivePostChange,
}: {
  postType: string;
  postTypeLabel?: string;
  postTypeSingularLabel?: string;
  postTypePublic?: boolean;
  shortcodes?: string[];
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

  const [editing, setEditing] = useState<PostItem | null>(null);
  const [isNew, setIsNew] = useState(false);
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
    setRevisions([]);
    setEditing(fresh);
    onActivePostChange(fresh);
  }

  function openExisting(p: PostItem) {
    setIsNew(false);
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
        onToast('success', `${singularLabel} created`);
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

  const label = postTypeLabel || (postType === 'page' ? 'Pages' : postType === 'post' ? 'Posts' : postType);
  const singularLabel =
    postType === 'page'
      ? 'Page'
      : postType === 'post'
        ? 'Post'
        : singularizeLabel(label, postTypeSingularLabel);

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">{label}</h1>
          <p className="gp-page-subtitle">
            Manage WordPress {label.toLowerCase()} (<code>{postType}</code>), blocks, custom fields, and revisions.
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
            New {singularLabel}
          </Button>
        </div>
      </div>

      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: viewMode === 'table' ? 'space-between' : 'flex-end',
          gap: 12,
          marginBottom: 16,
          flexWrap: 'wrap',
        }}
      >
        {viewMode === 'table' && (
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
        )}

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
              aria-label={`Search ${label.toLowerCase()}`}
              name="search"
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
      ) : posts.length === 0 ? (
        <div
          style={{
            background: 'var(--gp-surface)',
            border: '1px solid var(--gp-border)',
            borderRadius: 'var(--gp-radius-md)',
            padding: '44px 24px',
            textAlign: 'center',
            boxShadow: 'var(--gp-shadow-xs)',
          }}
        >
          <div
            style={{
              width: 44,
              height: 44,
              borderRadius: 12,
              background: 'var(--gp-surface-subtle)',
              border: '1px solid var(--gp-border)',
              display: 'inline-flex',
              alignItems: 'center',
              justifyContent: 'center',
              marginBottom: 12,
              color: 'var(--gp-text-muted)',
            }}
          >
            <FileText size={20} />
          </div>
          <div style={{ fontWeight: 650, fontSize: 15, color: 'var(--gp-text)' }}>
            No {label.toLowerCase()} found yet
          </div>
          <div style={{ fontSize: 13, color: 'var(--gp-text-muted)', marginTop: 4, marginBottom: 16 }}>
            {search.trim()
              ? `No entries matched "${search.trim()}". Try clearing your search filter.`
              : `Create your first ${singularLabel.toLowerCase()} to populate this WordPress post type (${postType}).`}
          </div>
          <Button variant="primary" size="sm" icon={<Plus size={14} />} onClick={openNew}>
            New {singularLabel}
          </Button>
        </div>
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
                    {postTypePublic && (
                      <div className="gp-mono" style={{ fontSize: 11.5, color: 'var(--gp-text-muted)' }}>
                        {p.url}
                      </div>
                    )}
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
                      {postTypePublic && (
                        <a href={p.url} target="_blank" rel="noreferrer">
                          <Button size="sm" variant="ghost" icon={<ExternalLink size={13} />}>
                            {p.status === 'publish' ? 'View' : 'Preview'}
                          </Button>
                        </a>
                      )}
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`Move ${p.title || singularLabel} to trash`}
                        icon={<Trash2 size={13} />}
                        onClick={() => handleTrash(p)}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <PostEditorDrawer
        editing={editing}
        isNew={isNew}
        postType={postType}
        singularLabel={singularLabel}
        shortcodes={shortcodes}
        revisions={revisions}
        saving={saving}
        onChange={setEditing}
        onSave={handleSave}
        onClose={() => {
          setEditing(null);
          onActivePostChange(null);
        }}
        onAskEditorAI={onAskEditorAI}
        onToast={onToast}
      />
    </div>
  );
}
