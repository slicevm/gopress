/**
 * Human-readable duration & label formatters shared across the GoPress Admin SPA.
 */

export function formatDurationUs(us: number): string {
  if (!Number.isFinite(us) || us <= 0) return '0 µs';
  if (us < 1000) return `${Math.round(us)} µs`;
  const ms = us / 1000;
  if (ms < 1000) return `${ms >= 100 ? ms.toFixed(1) : ms.toFixed(2)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

export function formatDurationMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0 ms';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

export function singularizeLabel(label: string, singularName?: string): string {
  if (singularName && singularName.trim()) return singularName.trim();
  const s = (label || '').trim();
  if (!s) return 'Item';
  if (/ies$/i.test(s)) return s.replace(/ies$/i, 'y');
  if (/(ches|shes|xes|zes|ses)$/i.test(s)) return s.replace(/es$/i, '');
  if (/s$/i.test(s) && !/ss$/i.test(s)) return s.slice(0, -1);
  return s;
}
