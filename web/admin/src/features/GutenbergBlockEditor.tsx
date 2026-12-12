import {
  ArrowDown,
  ArrowUp,
  Code,
  Copy,
  Eye,
  Heading,
  Image as ImageIcon,
  List as ListIcon,
  Minus,
  MousePointerClick,
  Plus,
  Quote,
  Sparkles,
  Trash2,
  Type,
} from 'lucide-react';
import { useMemo, useState } from 'react';
import { Button } from '../design-system/primitives/Button';

export type BlockType =
  | 'core/paragraph'
  | 'core/heading'
  | 'core/quote'
  | 'core/list'
  | 'core/image'
  | 'core/button'
  | 'core/code'
  | 'core/shortcode'
  | 'core/separator'
  | 'core/html';

export interface ParsedBlock {
  id: string;
  type: BlockType;
  attrs: Record<string, unknown>;
  text: string;
  secondary?: string; // e.g. button URL or image alt
  rawHtml?: string;
}

let blockSeq = 1;
function nextBlockId(): string {
  return `blk-${blockSeq++}`;
}

function stripOuterTag(html: string, tag: string): string {
  const re = new RegExp(`^\\s*<${tag}\\b[^>]*>([\\s\\S]*?)<\\/${tag}>\\s*$`, 'i');
  const m = re.exec(html.trim());
  return m ? m[1] : html.trim();
}

function unescapeBasic(s: string): string {
  return s
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#039;/g, "'")
    .replace(/&amp;/g, '&');
}

function escapeBasic(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function escapeAttr(s: string): string {
  return escapeBasic(s).replace(/"/g, '&quot;');
}

/**
 * Parses WordPress Gutenberg block markup into editable visual blocks,
 * preserving unrecognized or nested FSE blocks losslessly as `core/html`.
 */
export function parseGutenbergBlocks(markup: string): ParsedBlock[] {
  const src = (markup || '').trim();
  if (!src) {
    return [{ id: nextBlockId(), type: 'core/paragraph', attrs: {}, text: '' }];
  }

  const blocks: ParsedBlock[] = [];
  const blockRe = /<!--\s+wp:([a-z0-9-/]+)(?:\s+(\{[\s\S]*?\}))?\s+(\/?)-->/gi;
  let pos = 0;

  while (pos < src.length) {
    blockRe.lastIndex = pos;
    const m = blockRe.exec(src);
    if (!m) {
      const tail = src.slice(pos).trim();
      if (tail) {
        blocks.push({ id: nextBlockId(), type: 'core/html', attrs: {}, text: tail, rawHtml: tail });
      }
      break;
    }

    const before = src.slice(pos, m.index).trim();
    if (before) {
      blocks.push({ id: nextBlockId(), type: 'core/html', attrs: {}, text: before, rawHtml: before });
    }

    const rawName = m[1];
    const fullName = rawName.includes('/') ? rawName : `core/${rawName}`;
    let attrs: Record<string, unknown> = {};
    if (m[2]) {
      try {
        attrs = JSON.parse(m[2]);
      } catch {
        attrs = {};
      }
    }
    const selfClosing = m[3] === '/';
    const afterOpen = m.index + m[0].length;

    if (selfClosing) {
      if (fullName === 'core/separator') {
        blocks.push({ id: nextBlockId(), type: 'core/separator', attrs, text: '' });
      } else {
        blocks.push({ id: nextBlockId(), type: 'core/html', attrs, text: m[0], rawHtml: m[0] });
      }
      pos = afterOpen;
      continue;
    }

    // Find matching closing comment (accounting for nested same-type blocks)
    const closeToken = `<!-- /wp:${rawName} -->`;
    const openPrefix = `<!-- wp:${rawName}`;
    let depth = 1;
    let cursor = afterOpen;
    let closeIdx = -1;
    while (cursor < src.length) {
      const nextClose = src.indexOf(closeToken, cursor);
      if (nextClose < 0) break;
      const nextOpen = src.indexOf(openPrefix, cursor);
      if (nextOpen >= 0 && nextOpen < nextClose) {
        depth++;
        cursor = nextOpen + openPrefix.length;
        continue;
      }
      depth--;
      if (depth === 0) {
        closeIdx = nextClose;
        break;
      }
      cursor = nextClose + closeToken.length;
    }

    if (closeIdx < 0) {
      const rest = src.slice(m.index).trim();
      blocks.push({ id: nextBlockId(), type: 'core/html', attrs, text: rest, rawHtml: rest });
      break;
    }

    const inner = src.slice(afterOpen, closeIdx).trim();
    const whole = src.slice(m.index, closeIdx + closeToken.length);
    pos = closeIdx + closeToken.length;

    switch (fullName) {
      case 'core/paragraph':
        blocks.push({ id: nextBlockId(), type: 'core/paragraph', attrs, text: unescapeBasic(stripOuterTag(inner, 'p')) });
        break;
      case 'core/heading': {
        const hMatch = /^<h([1-6])\b[^>]*>([\s\S]*?)<\/h\1>$/i.exec(inner);
        const level = Number(attrs.level ?? (hMatch ? Number(hMatch[1]) : 2)) || 2;
        blocks.push({
          id: nextBlockId(),
          type: 'core/heading',
          attrs: { ...attrs, level },
          text: unescapeBasic(hMatch ? hMatch[2] : inner),
        });
        break;
      }
      case 'core/quote': {
        const innerQ = stripOuterTag(inner, 'blockquote');
        blocks.push({ id: nextBlockId(), type: 'core/quote', attrs, text: unescapeBasic(stripOuterTag(innerQ, 'p')) });
        break;
      }
      case 'core/list': {
        const items: string[] = [];
        const liRe = /<li\b[^>]*>([\s\S]*?)<\/li>/gi;
        let lm: RegExpExecArray | null;
        while ((lm = liRe.exec(inner)) !== null) {
          items.push(unescapeBasic(lm[1].trim()));
        }
        blocks.push({
          id: nextBlockId(),
          type: 'core/list',
          attrs,
          text: items.length > 0 ? items.join('\n') : inner,
        });
        break;
      }
      case 'core/image': {
        const srcM = /src=["']([^"']+)["']/i.exec(inner);
        const altM = /alt=["']([^"']*)["']/i.exec(inner);
        blocks.push({
          id: nextBlockId(),
          type: 'core/image',
          attrs,
          text: srcM ? srcM[1] : '',
          secondary: altM ? unescapeBasic(altM[1]) : '',
        });
        break;
      }
      case 'core/button':
      case 'core/buttons': {
        const aM = /<a\b[^>]*href=["']([^"']*)["'][^>]*>([\s\S]*?)<\/a>/i.exec(inner);
        if (aM) {
          blocks.push({
            id: nextBlockId(),
            type: 'core/button',
            attrs,
            text: unescapeBasic(aM[2].trim()),
            secondary: aM[1],
          });
        } else {
          blocks.push({ id: nextBlockId(), type: 'core/html', attrs, text: whole, rawHtml: whole });
        }
        break;
      }
      case 'core/code': {
        const cM = /<code\b[^>]*>([\s\S]*?)<\/code>/i.exec(inner);
        blocks.push({
          id: nextBlockId(),
          type: 'core/code',
          attrs,
          text: unescapeBasic(cM ? cM[1] : inner),
        });
        break;
      }
      case 'core/shortcode':
        blocks.push({ id: nextBlockId(), type: 'core/shortcode', attrs, text: inner });
        break;
      case 'core/separator':
        blocks.push({ id: nextBlockId(), type: 'core/separator', attrs, text: '' });
        break;
      default:
        blocks.push({ id: nextBlockId(), type: 'core/html', attrs, text: whole, rawHtml: whole });
        break;
    }
  }

  return blocks.length > 0 ? blocks : [{ id: nextBlockId(), type: 'core/paragraph', attrs: {}, text: '' }];
}

/**
 * Serializes editable visual blocks back into canonical WordPress Gutenberg block markup.
 */
export function serializeGutenbergBlocks(blocks: ParsedBlock[]): string {
  return blocks
    .map((b) => {
      switch (b.type) {
        case 'core/paragraph':
          return `<!-- wp:paragraph -->\n<p>${b.text}</p>\n<!-- /wp:paragraph -->`;
        case 'core/heading': {
          const lvl = Math.min(6, Math.max(1, Number(b.attrs.level ?? 2) || 2));
          const attrJson = lvl === 2 ? '' : ` {"level":${lvl}}`;
          return `<!-- wp:heading${attrJson} -->\n<h${lvl} class="wp-block-heading">${b.text}</h${lvl}>\n<!-- /wp:heading -->`;
        }
        case 'core/quote':
          return `<!-- wp:quote -->\n<blockquote class="wp-block-quote"><p>${b.text}</p></blockquote>\n<!-- /wp:quote -->`;
        case 'core/list': {
          const lines = b.text
            .split('\n')
            .map((l) => l.trim())
            .filter(Boolean)
            .map((l) => `<li>${l}</li>`)
            .join('');
          return `<!-- wp:list -->\n<ul>${lines}</ul>\n<!-- /wp:list -->`;
        }
        case 'core/image': {
          const url = escapeAttr(b.text.trim());
          const alt = escapeAttr((b.secondary || '').trim());
          return `<!-- wp:image -->\n<figure class="wp-block-image"><img src="${url}" alt="${alt}" /></figure>\n<!-- /wp:image -->`;
        }
        case 'core/button': {
          const label = escapeBasic(b.text.trim() || 'Click Here');
          const href = escapeAttr((b.secondary || '#').trim());
          return `<!-- wp:buttons -->\n<div class="wp-block-buttons"><!-- wp:button -->\n<div class="wp-block-button"><a class="wp-block-button__link wp-element-button" href="${href}">${label}</a></div>\n<!-- /wp:button --></div>\n<!-- /wp:buttons -->`;
        }
        case 'core/code':
          return `<!-- wp:code -->\n<pre class="wp-block-code"><code>${escapeBasic(b.text)}</code></pre>\n<!-- /wp:code -->`;
        case 'core/shortcode':
          return `<!-- wp:shortcode -->\n${b.text.trim()}\n<!-- /wp:shortcode -->`;
        case 'core/separator':
          return `<!-- wp:separator -->\n<hr class="wp-block-separator has-alpha-channel-opacity"/>\n<!-- /wp:separator -->`;
        case 'core/html':
        default:
          return b.text;
      }
    })
    .filter((s) => s.trim() !== '')
    .join('\n\n');
}

const BLOCK_LABELS: Record<BlockType, string> = {
  'core/paragraph': 'Paragraph',
  'core/heading': 'Heading',
  'core/quote': 'Quote',
  'core/list': 'List',
  'core/image': 'Image',
  'core/button': 'Button',
  'core/code': 'Code',
  'core/shortcode': 'Shortcode',
  'core/separator': 'Divider',
  'core/html': 'Block HTML',
};

export function GutenbergBlockEditor({
  value,
  onChange,
  shortcodes = [],
  minHeight = 280,
}: {
  value: string;
  onChange: (nextMarkup: string) => void;
  shortcodes?: string[];
  minHeight?: number;
}) {
  const [mode, setMode] = useState<'visual' | 'code'>('visual');
  const [selectedId, setSelectedId] = useState<string | null>(null);

  const blocks = useMemo(() => parseGutenbergBlocks(value), [value]);

  function commit(next: ParsedBlock[]) {
    onChange(serializeGutenbergBlocks(next));
  }

  function updateBlock(idx: number, patch: Partial<ParsedBlock>) {
    const next = blocks.map((b, i) => (i === idx ? { ...b, ...patch } : b));
    commit(next);
  }

  function moveBlock(idx: number, delta: -1 | 1) {
    const target = idx + delta;
    if (target < 0 || target >= blocks.length) return;
    const next = [...blocks];
    const [item] = next.splice(idx, 1);
    next.splice(target, 0, item);
    commit(next);
  }

  function duplicateBlock(idx: number) {
    const src = blocks[idx];
    const copy: ParsedBlock = { ...src, id: nextBlockId(), attrs: { ...src.attrs } };
    const next = [...blocks];
    next.splice(idx + 1, 0, copy);
    commit(next);
  }

  function removeBlock(idx: number) {
    const next = blocks.filter((_, i) => i !== idx);
    commit(next.length > 0 ? next : [{ id: nextBlockId(), type: 'core/paragraph', attrs: {}, text: '' }]);
  }

  function addBlock(type: BlockType) {
    const defaults: Record<BlockType, Partial<ParsedBlock>> = {
      'core/paragraph': { text: 'Write your paragraph here...' },
      'core/heading': { attrs: { level: 2 }, text: 'Section Heading' },
      'core/quote': { text: 'Insert an inspiring pull quote here.' },
      'core/list': { text: 'First list item\nSecond list item' },
      'core/image': { text: '/wp-content/uploads/', secondary: 'Image description' },
      'core/button': { text: 'Learn More', secondary: '/' },
      'core/code': { text: '// Add code snippet here' },
      'core/shortcode': { text: shortcodes[0] ? `[${shortcodes[0]}]` : '[contact-form-7 title="Contact form 1"]' },
      'core/separator': { text: '' },
      'core/html': { text: '<!-- wp:group -->\n<div class="wp-block-group"></div>\n<!-- /wp:group -->' },
    };
    const fresh: ParsedBlock = {
      id: nextBlockId(),
      type,
      attrs: defaults[type].attrs || {},
      text: defaults[type].text || '',
      secondary: defaults[type].secondary,
    };
    const next = [...blocks, fresh];
    setSelectedId(fresh.id);
    commit(next);
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      {/* Top Editor Bar: Visual / Code Switcher + Block Inserter */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <div className="gp-seg">
          <button
            type="button"
            className={`gp-seg-btn ${mode === 'visual' ? 'active' : ''}`}
            onClick={() => setMode('visual')}
          >
            <Eye size={13} /> Visual Blocks ({blocks.length})
          </button>
          <button
            type="button"
            className={`gp-seg-btn ${mode === 'code' ? 'active' : ''}`}
            onClick={() => setMode('code')}
          >
            <Code size={13} /> Code HTML
          </button>
        </div>

        {mode === 'visual' && (
          <div style={{ display: 'flex', gap: 5, flexWrap: 'wrap' }}>
            <Button type="button" size="sm" variant="secondary" icon={<Type size={12} />} onClick={() => addBlock('core/paragraph')}>
              Text
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<Heading size={12} />} onClick={() => addBlock('core/heading')}>
              Heading
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<Quote size={12} />} onClick={() => addBlock('core/quote')}>
              Quote
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<ListIcon size={12} />} onClick={() => addBlock('core/list')}>
              List
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<ImageIcon size={12} />} onClick={() => addBlock('core/image')}>
              Image
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<MousePointerClick size={12} />} onClick={() => addBlock('core/button')}>
              Button
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<Sparkles size={12} />} onClick={() => addBlock('core/shortcode')}>
              Shortcode
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<Code size={12} />} onClick={() => addBlock('core/code')}>
              Code
            </Button>
            <Button type="button" size="sm" variant="secondary" icon={<Minus size={12} />} onClick={() => addBlock('core/separator')}>
              Divider
            </Button>
          </div>
        )}
      </div>

      {mode === 'code' ? (
        <textarea
          id="gp-editor-content"
          name="content"
          className="gp-textarea gp-mono"
          style={{ minHeight, fontSize: 12.5, lineHeight: 1.55, fontVariantLigatures: 'none' }}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
            minHeight,
            padding: 12,
            borderRadius: 10,
            border: '1px solid var(--gp-border)',
            background: 'var(--gp-surface-subtle)',
          }}
        >
          {blocks.map((blk, idx) => {
            const isSel = selectedId === blk.id;
            return (
              <div
                key={blk.id}
                onClick={() => setSelectedId(blk.id)}
                style={{
                  background: 'var(--gp-surface)',
                  border: isSel ? '1.5px solid var(--gp-primary)' : '1px solid var(--gp-border)',
                  borderRadius: 9,
                  padding: '10px 12px',
                  boxShadow: isSel ? '0 0 0 3px var(--gp-primary-soft)' : 'var(--gp-shadow-xs)',
                  transition: 'border-color 120ms ease',
                }}
              >
                {/* Block Header Toolbar */}
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    marginBottom: 8,
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <span
                      style={{
                        fontSize: 10.5,
                        fontWeight: 700,
                        textTransform: 'uppercase',
                        letterSpacing: '0.05em',
                        color: 'var(--gp-text-muted)',
                      }}
                    >
                      {BLOCK_LABELS[blk.type]}
                    </span>
                    {blk.type === 'core/heading' && (
                      <div style={{ display: 'inline-flex', gap: 3 }}>
                        {[1, 2, 3, 4].map((lvl) => (
                          <button
                            key={lvl}
                            type="button"
                            onClick={() => updateBlock(idx, { attrs: { ...blk.attrs, level: lvl } })}
                            style={{
                              padding: '1px 6px',
                              fontSize: 11,
                              fontWeight: 700,
                              borderRadius: 5,
                              border: '1px solid var(--gp-border)',
                              background:
                                (Number(blk.attrs.level ?? 2) || 2) === lvl
                                  ? 'var(--gp-primary)'
                                  : 'var(--gp-surface-subtle)',
                              color:
                                (Number(blk.attrs.level ?? 2) || 2) === lvl ? '#fff' : 'var(--gp-text-secondary)',
                              cursor: 'pointer',
                            }}
                          >
                            H{lvl}
                          </button>
                        ))}
                      </div>
                    )}
                    {blk.type === 'core/shortcode' && shortcodes.length > 0 && (
                      <select
                        aria-label="Insert registered shortcode"
                        className="gp-select gp-mono"
                        style={{ width: 'auto', padding: '2px 8px', fontSize: 11 }}
                        value=""
                        onChange={(e) => {
                          if (e.target.value) updateBlock(idx, { text: `[${e.target.value}]` });
                        }}
                      >
                        <option value="">Pick shortcode...</option>
                        {shortcodes.map((sc) => (
                          <option key={sc} value={sc}>
                            [{sc}]
                          </option>
                        ))}
                      </select>
                    )}
                  </div>

                  <div style={{ display: 'inline-flex', alignItems: 'center', gap: 3 }}>
                    <button
                      type="button"
                      aria-label="Move block up"
                      disabled={idx === 0}
                      onClick={(e) => {
                        e.stopPropagation();
                        moveBlock(idx, -1);
                      }}
                      style={{
                        border: 'none',
                        background: 'transparent',
                        color: 'var(--gp-text-muted)',
                        cursor: idx === 0 ? 'not-allowed' : 'pointer',
                        padding: 4,
                      }}
                    >
                      <ArrowUp size={13} />
                    </button>
                    <button
                      type="button"
                      aria-label="Move block down"
                      disabled={idx === blocks.length - 1}
                      onClick={(e) => {
                        e.stopPropagation();
                        moveBlock(idx, 1);
                      }}
                      style={{
                        border: 'none',
                        background: 'transparent',
                        color: 'var(--gp-text-muted)',
                        cursor: idx === blocks.length - 1 ? 'not-allowed' : 'pointer',
                        padding: 4,
                      }}
                    >
                      <ArrowDown size={13} />
                    </button>
                    <button
                      type="button"
                      aria-label="Duplicate block"
                      onClick={(e) => {
                        e.stopPropagation();
                        duplicateBlock(idx);
                      }}
                      style={{
                        border: 'none',
                        background: 'transparent',
                        color: 'var(--gp-text-muted)',
                        cursor: 'pointer',
                        padding: 4,
                      }}
                    >
                      <Copy size={13} />
                    </button>
                    <button
                      type="button"
                      aria-label="Delete block"
                      onClick={(e) => {
                        e.stopPropagation();
                        removeBlock(idx);
                      }}
                      style={{
                        border: 'none',
                        background: 'transparent',
                        color: 'var(--gp-danger)',
                        cursor: 'pointer',
                        padding: 4,
                      }}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>

                {/* Block Body Editor */}
                {blk.type === 'core/heading' && (
                  <input
                    className="gp-input"
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                    placeholder="Heading text..."
                    style={{
                      fontWeight: 700,
                      fontSize:
                        (Number(blk.attrs.level ?? 2) || 2) === 1
                          ? 22
                          : (Number(blk.attrs.level ?? 2) || 2) === 2
                            ? 18
                            : 15,
                    }}
                  />
                )}

                {blk.type === 'core/paragraph' && (
                  <textarea
                    className="gp-textarea"
                    style={{ minHeight: 62, fontSize: 13.5 }}
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                    placeholder="Start writing..."
                  />
                )}

                {blk.type === 'core/quote' && (
                  <div style={{ borderLeft: '3px solid var(--gp-primary)', paddingLeft: 10 }}>
                    <textarea
                      className="gp-textarea"
                      style={{ minHeight: 56, fontStyle: 'italic' }}
                      value={blk.text}
                      onChange={(e) => updateBlock(idx, { text: e.target.value })}
                      placeholder="Pull quote..."
                    />
                  </div>
                )}

                {blk.type === 'core/list' && (
                  <textarea
                    className="gp-textarea"
                    style={{ minHeight: 72 }}
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                    placeholder="One bullet item per line..."
                  />
                )}

                {blk.type === 'core/image' && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                      <input
                        className="gp-input gp-mono"
                        value={blk.text}
                        onChange={(e) => updateBlock(idx, { text: e.target.value })}
                        placeholder="Image URL (/wp-content/uploads/...)"
                      />
                      <input
                        className="gp-input"
                        value={blk.secondary || ''}
                        onChange={(e) => updateBlock(idx, { secondary: e.target.value })}
                        placeholder="Alt text..."
                      />
                    </div>
                    {blk.text && (
                      <img
                        src={blk.text}
                        alt={blk.secondary || 'Preview'}
                        style={{ maxHeight: 160, borderRadius: 6, objectFit: 'cover', alignSelf: 'flex-start' }}
                        onError={(e) => {
                          (e.currentTarget as HTMLImageElement).style.display = 'none';
                        }}
                      />
                    )}
                  </div>
                )}

                {blk.type === 'core/button' && (
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                    <input
                      className="gp-input"
                      value={blk.text}
                      onChange={(e) => updateBlock(idx, { text: e.target.value })}
                      placeholder="Button label..."
                    />
                    <input
                      className="gp-input gp-mono"
                      value={blk.secondary || ''}
                      onChange={(e) => updateBlock(idx, { secondary: e.target.value })}
                      placeholder="https://... or /path/"
                    />
                  </div>
                )}

                {blk.type === 'core/shortcode' && (
                  <input
                    className="gp-input gp-mono"
                    style={{ fontVariantLigatures: 'none' }}
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                    placeholder="[shortcode attr=&quot;val&quot;]"
                  />
                )}

                {blk.type === 'core/code' && (
                  <textarea
                    className="gp-textarea gp-mono"
                    style={{
                      minHeight: 84,
                      fontSize: 12,
                      background: '#0f1218',
                      color: '#e2e8f0',
                      fontVariantLigatures: 'none',
                    }}
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                  />
                )}

                {blk.type === 'core/separator' && (
                  <hr style={{ border: 'none', borderTop: '2px solid var(--gp-border-strong)', margin: '8px 0' }} />
                )}

                {blk.type === 'core/html' && (
                  <textarea
                    className="gp-textarea gp-mono"
                    style={{ minHeight: 74, fontSize: 12, fontVariantLigatures: 'none' }}
                    value={blk.text}
                    onChange={(e) => updateBlock(idx, { text: e.target.value })}
                  />
                )}
              </div>
            );
          })}

          <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 4 }}>
            <Button type="button" size="sm" variant="ghost" icon={<Plus size={13} />} onClick={() => addBlock('core/paragraph')}>
              Add Block
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
