/**
 * @gopress/php-rt — Zero-Overhead-When-Off Hotspot Profiler (GOPRESS_JS_PROFILE=1)
 * Tracks call counts and cumulative wall-clock ms inside SliceVM Boa without touching
 * production performance (single boolean guard evaluated once at isolate boot).
 */

declare const process: { env?: Record<string, string | undefined> } | undefined;

export const jsProfOn: boolean =
  typeof process !== "undefined" && process?.env?.GOPRESS_JS_PROFILE === "1";

interface ProfBucket {
  calls: number;
  ms: number;
}

const buckets = new Map<string, ProfBucket>();

export function profNow(): number {
  return typeof performance !== "undefined" && typeof performance.now === "function"
    ? performance.now()
    : Date.now();
}

export function profAdd(name: string, elapsedMs: number): void {
  let b = buckets.get(name);
  if (!b) {
    b = { calls: 0, ms: 0 };
    buckets.set(name, b);
  }
  b.calls++;
  b.ms += elapsedMs;
}

export function profCount(name: string): void {
  let b = buckets.get(name);
  if (!b) {
    b = { calls: 0, ms: 0 };
    buckets.set(name, b);
  }
  b.calls++;
}

export function profReset(): void {
  if (jsProfOn) buckets.clear();
}

export function profFormat(label: string, totalMs: number, minTotalMs = 200): string {
  if (!jsProfOn || totalMs < minTotalMs || buckets.size === 0) return "";
  const rows = Array.from(buckets.entries()).sort((a, b) => b[1].ms - a[1].ms || b[1].calls - a[1].calls);
  const top = rows.slice(0, 20);
  const lines = [`[js-prof] ${label} total=${totalMs.toFixed(1)}ms`];
  for (let i = 0; i < top.length; i++) {
    const [k, v] = top[i];
    lines.push(`  ${k.padEnd(36)} calls=${String(v.calls).padStart(7)} ms=${v.ms.toFixed(1).padStart(7)}`);
  }
  return lines.join("\n");
}
