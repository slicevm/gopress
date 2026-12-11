import { Copy, FileIcon, ShieldCheck, Upload } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { api } from '../api/client';
import type { MediaItem } from '../api/types';
import { Badge } from '../design-system/primitives/Badge';
import { Button } from '../design-system/primitives/Button';

export function MediaView({
  onToast,
  onRefreshBoot,
}: {
  onToast: (tone: 'success' | 'error', text: string) => void;
  onRefreshBoot: () => void;
}) {
  const [items, setItems] = useState<MediaItem[]>([]);
  const [uploading, setUploading] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [brokenIds, setBrokenIds] = useState<Record<number, boolean>>({});
  const inputRef = useRef<HTMLInputElement>(null);

  async function load() {
    try {
      const list = await api.listMedia();
      setItems(list || []);
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  useEffect(() => {
    load();
  }, []);

  async function handleFiles(files: FileList | null) {
    if (!files || files.length === 0) return;
    setUploading(true);
    try {
      for (const file of Array.from(files)) {
        await api.uploadMedia(file);
      }
      onToast('success', `Uploaded ${files.length} file(s) with magic-byte MIME verification`);
      await load();
      onRefreshBoot();
    } catch (err) {
      onToast('error', (err as Error).message);
    } finally {
      setUploading(false);
    }
  }

  return (
    <div>
      <div className="gp-page-header">
        <div>
          <h1 className="gp-page-title">Media Library</h1>
          <p className="gp-page-subtitle">
            Magic-byte MIME validated uploads with automatic Go thumbnail generation and native <code>wp_posts</code> attachments.
          </p>
        </div>
        <Button variant="primary" icon={<Upload size={14} />} disabled={uploading} onClick={() => inputRef.current?.click()}>
          {uploading ? 'Uploading...' : 'Upload Media'}
        </Button>
        <input
          ref={inputRef}
          type="file"
          multiple
          hidden
          accept="image/png,image/jpeg,image/gif,image/webp,application/pdf,text/plain"
          onChange={(e) => handleFiles(e.target.files)}
        />
      </div>

      {/* Dropzone */}
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setDragOver(true);
        }}
        onDragLeave={() => setDragOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragOver(false);
          handleFiles(e.dataTransfer.files);
        }}
        onClick={() => inputRef.current?.click()}
        style={{
          border: `2px dashed ${dragOver ? 'var(--gp-primary)' : 'var(--gp-border-strong)'}`,
          background: dragOver ? 'var(--gp-primary-soft)' : 'var(--gp-surface)',
          borderRadius: 'var(--gp-radius-md)',
          padding: '28px 20px',
          textAlign: 'center',
          cursor: 'pointer',
          marginBottom: 22,
          transition: 'all 140ms ease',
        }}
      >
        <Upload size={26} color="var(--gp-primary)" style={{ marginBottom: 8 }} />
        <div style={{ fontWeight: 650, fontSize: 14.5 }}>Drop PNG, JPEG, WebP, GIF, or PDF files here</div>
        <div style={{ fontSize: 12.5, color: 'var(--gp-text-muted)', marginTop: 4, display: 'inline-flex', alignItems: 'center', gap: 5 }}>
          <ShieldCheck size={13} color="var(--gp-success)" /> PHP, HTML, SVG, and polyglot uploads are rejected at the magic-byte layer
        </div>
      </div>

      {/* Media Grid */}
      {items.length === 0 ? (
        <div style={{ textAlign: 'center', padding: 48, color: 'var(--gp-text-muted)' }}>
          No media attachments yet. Upload an image above to test GoPress native media handling.
        </div>
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(210px, 1fr))',
            gap: 14,
          }}
        >
          {items.map((m) => (
            <div
              key={m.id}
              style={{
                background: 'var(--gp-surface)',
                border: '1px solid var(--gp-border)',
                borderRadius: 10,
                overflow: 'hidden',
                boxShadow: 'var(--gp-shadow-xs)',
              }}
            >
              <div
                style={{
                  height: 140,
                  background: 'var(--gp-surface-subtle)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  overflow: 'hidden',
                }}
              >
                {m.mime_type.startsWith('image/') && !brokenIds[m.id] ? (
                  <img
                    src={m.url}
                    alt={m.title}
                    onError={() => setBrokenIds((prev) => ({ ...prev, [m.id]: true }))}
                    style={{ width: '100%', height: '100%', objectFit: 'cover' }}
                  />
                ) : (
                  <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 6, color: 'var(--gp-text-muted)' }}>
                    <FileIcon size={30} />
                    <span style={{ fontSize: 11 }}>{brokenIds[m.id] ? 'Preview unavailable' : m.mime_type}</span>
                  </div>
                )}
              </div>
              <div style={{ padding: 11 }}>
                <div
                  style={{
                    fontWeight: 600,
                    fontSize: 13,
                    whiteSpace: 'nowrap',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                  }}
                >
                  {m.title}
                </div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginTop: 8 }}>
                  <Badge tone="neutral">{m.mime_type.split('/')[1] || m.mime_type}</Badge>
                  <Button
                    size="sm"
                    variant="ghost"
                    icon={<Copy size={12} />}
                    onClick={() => {
                      navigator.clipboard?.writeText(m.url);
                      onToast('success', 'Copied media URL');
                    }}
                  >
                    Copy
                  </Button>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
