import { describe, expect, it } from 'vitest';
import { disk, diskPercent, load, NO_SAMPLE, pct } from './system';

const GB = 1024 ** 3;

describe('server load readout', () => {
  it('colours amber from 75 % and red from 90 %', () => {
    expect(load(0)).toBe('ok');
    expect(load(74.9)).toBe('ok');
    expect(load(75)).toBe('warn');
    expect(load(89)).toBe('warn');
    expect(load(90)).toBe('high');
    expect(load(100)).toBe('high');
    expect(load(null)).toBe('ok');
  });

  it('shows a percentage, or a dash when unknown', () => {
    expect(pct(12)).toBe('12%');
    expect(pct(null)).toBe('–');
  });

  it('shows the disk as used of total in GB', () => {
    const s = { ...NO_SAMPLE, diskUsed: 16.2 * GB, diskTotal: 24.5 * GB };
    expect(disk(s)).toBe('16 / 25 GB');
    expect(disk(s, true)).toBe('16/25G');
    expect(disk({ ...s, diskUsed: 3.44 * GB })).toBe('3.4 / 25 GB');
    expect(disk({ ...s, diskUsed: 3 * GB })).toBe('3 / 25 GB');
    expect(disk({ ...s, diskUsed: 800 * GB, diskTotal: 1536 * GB })).toBe('800 GB / 1.5 TB');
    expect(disk({ ...s, diskUsed: 800 * GB, diskTotal: 1536 * GB }, true)).toBe('800G/1.5T');
    expect(disk(NO_SAMPLE)).toBe('–');
    expect(disk({ ...s, diskTotal: 0 })).toBe('–');
  });

  it('measures the disk by the share used', () => {
    expect(diskPercent({ ...NO_SAMPLE, diskUsed: 90, diskTotal: 100 })).toBe(90);
    expect(diskPercent(NO_SAMPLE)).toBeNull();
  });
});
