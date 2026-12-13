// Formatting of the server load readout in the header.

import type { SystemSample } from './types';

/** A sample with every value unreadable. */
export const NO_SAMPLE: SystemSample = { cpu: null, ram: null, diskUsed: null, diskTotal: null };

/** Shown for a value that could not be read. */
export const DASH = '–';

/** How loaded a percentage is: amber from 75 %, red from 90 %. */
export type Load = 'ok' | 'warn' | 'high';

export function load(percent: number | null): Load {
  if (percent === null || !Number.isFinite(percent)) return 'ok';
  return percent >= 90 ? 'high' : percent >= 75 ? 'warn' : 'ok';
}

/** "12%", or a dash when unknown. */
export function pct(percent: number | null): string {
  return percent === null ? DASH : `${Math.round(percent)}%`;
}

/** The share of the disk in use, percent; null when unknown. */
export function diskPercent(s: SystemSample): number | null {
  return s.diskUsed === null || s.diskTotal === null || s.diskTotal <= 0 ? null : (s.diskUsed / s.diskTotal) * 100;
}

const GB = 1024 ** 3;

/** Size in GB (1024³ bytes, as `df -h` counts), or TB from 1000 GB: whole numbers from 10, one decimal below. */
function size(bytes: number): { n: string; unit: 'GB' | 'TB' } {
  let v = bytes / GB;
  let unit: 'GB' | 'TB' = 'GB';
  if (v >= 1000) {
    v /= 1024;
    unit = 'TB';
  }
  return { n: v >= 10 ? String(Math.round(v)) : v.toFixed(1).replace(/\.0$/, ''), unit };
}

/** "16 / 25 GB" (or "800 GB / 1.5 TB"); compact: "16/25G". A dash when unknown. */
export function disk(s: SystemSample, compact = false): string {
  if (s.diskUsed === null || s.diskTotal === null || s.diskTotal <= 0) return DASH;
  const u = size(s.diskUsed);
  const t = size(s.diskTotal);
  if (compact) return u.unit === t.unit ? `${u.n}/${t.n}${t.unit[0]}` : `${u.n}${u.unit[0]}/${t.n}${t.unit[0]}`;
  return u.unit === t.unit ? `${u.n} / ${t.n} ${t.unit}` : `${u.n} ${u.unit} / ${t.n} ${t.unit}`;
}
