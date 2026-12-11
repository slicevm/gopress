import {
  ArrowRight,
  Bot,
  Box,
  Compass,
  FileText,
  Layers,
  Palette,
  Puzzle,
  Search,
  Settings,
  Sparkles,
} from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';

export interface CommandAction {
  id: string;
  label: string;
  group: string;
  keywords?: string;
  onSelect: () => void;
}

function renderGroupIcon(group: string) {
  switch (group) {
    case 'Navigate':
      return <Compass size={14} color="var(--gp-primary)" />;
    case 'Content':
      return <FileText size={14} color="#0d9488" />;
    case 'Custom Post Types':
      return <Box size={14} color="#d97706" />;
    case 'Plugin Screens':
      return <Puzzle size={14} color="#7c3aed" />;
    case 'Extend':
      return <Layers size={14} color="#2563eb" />;
    case 'System':
      return <Settings size={14} color="var(--gp-text-secondary)" />;
    case 'AI Agent':
      return <Bot size={14} color="#7c3aed" />;
    case 'Appearance':
      return <Palette size={14} color="#e11d48" />;
    default:
      return <Sparkles size={14} color="var(--gp-primary)" />;
  }
}

export function CommandPalette({
  open,
  onClose,
  actions,
}: {
  open: boolean;
  onClose: () => void;
  actions: CommandAction[];
}) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);

  useEffect(() => {
    if (open) {
      setQuery('');
      setActiveIndex(0);
    }
  }, [open]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return actions.filter(
      (a) =>
        !q ||
        a.label.toLowerCase().includes(q) ||
        a.group.toLowerCase().includes(q) ||
        (a.keywords && a.keywords.toLowerCase().includes(q)),
    );
  }, [actions, query]);

  const grouped = useMemo(() => {
    const map = new Map<string, Array<{ action: CommandAction; flatIdx: number }>>();
    filtered.forEach((action, flatIdx) => {
      const list = map.get(action.group) || [];
      list.push({ action, flatIdx });
      map.set(action.group, list);
    });
    return Array.from(map.entries());
  }, [filtered]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  if (!open) return null;

  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 80,
        background: 'rgba(15, 23, 42, 0.5)',
        backdropFilter: 'blur(3px)',
        display: 'flex',
        alignItems: 'flex-start',
        justifyContent: 'center',
        paddingTop: '11vh',
      }}
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        style={{
          width: 'min(600px, 92vw)',
          background: 'var(--gp-surface)',
          border: '1px solid var(--gp-border-strong)',
          borderRadius: 'var(--gp-radius-lg)',
          boxShadow: 'var(--gp-shadow-lg)',
          overflow: 'hidden',
          display: 'flex',
          flexDirection: 'column',
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            padding: '13px 16px',
            borderBottom: '1px solid var(--gp-border)',
          }}
        >
          <Search size={17} color="var(--gp-text-muted)" />
          <input
            autoFocus
            aria-label="Search commands"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                onClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                setActiveIndex((i) => (filtered.length > 0 ? (i + 1) % filtered.length : 0));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setActiveIndex((i) => (filtered.length > 0 ? (i - 1 + filtered.length) % filtered.length : 0));
              } else if (e.key === 'Enter' && filtered[activeIndex]) {
                e.preventDefault();
                filtered[activeIndex].onSelect();
                onClose();
              }
            }}
            placeholder="Jump to posts, users, plugins, CPTs, or AI modes..."
            style={{
              flex: 1,
              border: 'none',
              outline: 'none',
              background: 'transparent',
              fontSize: 14.5,
              color: 'var(--gp-text)',
            }}
          />
          <span className="gp-kbd">ESC</span>
        </div>

        <div style={{ maxHeight: 360, overflowY: 'auto', padding: '6px 8px 10px' }}>
          {filtered.length === 0 ? (
            <div style={{ padding: 28, textAlign: 'center', color: 'var(--gp-text-muted)' }}>
              No matching commands
            </div>
          ) : (
            grouped.map(([groupName, entries]) => (
              <div key={groupName} style={{ marginBottom: 6 }}>
                <div
                  style={{
                    fontSize: 10.5,
                    fontWeight: 700,
                    textTransform: 'uppercase',
                    letterSpacing: '0.06em',
                    color: 'var(--gp-text-muted)',
                    padding: '8px 12px 4px',
                  }}
                >
                  {groupName}
                </div>
                {entries.map(({ action, flatIdx }) => {
                  const isActive = flatIdx === activeIndex;
                  return (
                    <button
                      key={action.id}
                      type="button"
                      onMouseEnter={() => setActiveIndex(flatIdx)}
                      onClick={() => {
                        action.onSelect();
                        onClose();
                      }}
                      style={{
                        width: '100%',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 10,
                        padding: '8px 12px',
                        borderRadius: 8,
                        border: 'none',
                        background: isActive ? 'var(--gp-surface-hover)' : 'transparent',
                        cursor: 'pointer',
                        textAlign: 'left',
                      }}
                    >
                      <span style={{ display: 'flex', alignItems: 'center', gap: 9, fontWeight: 500, minWidth: 0 }}>
                        <span style={{ flexShrink: 0, display: 'inline-flex' }}>
                          {renderGroupIcon(action.group)}
                        </span>
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {action.label}
                        </span>
                      </span>
                      <ArrowRight
                        size={12}
                        style={{
                          flexShrink: 0,
                          color: isActive ? 'var(--gp-primary)' : 'var(--gp-text-muted)',
                          opacity: isActive ? 1 : 0.45,
                        }}
                      />
                    </button>
                  );
                })}
              </div>
            ))
          )}
        </div>

        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            padding: '8px 14px',
            borderTop: '1px solid var(--gp-border)',
            background: 'var(--gp-surface-subtle)',
            fontSize: 11.5,
            color: 'var(--gp-text-muted)',
          }}
        >
          <span>↑↓ Navigate · ↵ Open · Esc Close</span>
          <span>{filtered.length} commands</span>
        </div>
      </div>
    </div>
  );
}
