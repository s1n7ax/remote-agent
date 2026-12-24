import { describe, expect, it } from 'vitest';
import { proofLayout } from './proofTests';

// Rendered by skills/verify/scripts/report.py (render_markdown), with the
// screenshot links already pointing at stored artifacts, as a proof holds them.
const REPORT = `# Verification 3 — g

- **Before:** \`main\` (1a2b3c4)
- **After:** \`feat\` (5d6e7f8)
- **Date:** 2026-12-21

**Result:** 1 PASS · 1 FAIL · 1 NOT RUN

| # | Test | Verdict |
| - | ---- | ------- |
| 1 | Profile image is a \`circle\` | ✅ PASS |
| 2 | Phone layout | ❌ FAIL |
| 3 | Admin reset | ⏸️ NOT RUN |

## 1. Profile image is a \`circle\` — ✅ PASS

1. Open
2. Check \\| it

| Before | After |
| ------ | ----- |
| ![screenshot](/api/artifacts/b1)<br>Square. | ![screenshot](/api/artifacts/a1)<br>Circle. |

**After (text):**

~~~~
Profile
[Save]
~~~~

## 2. Phone layout — ❌ FAIL

**What happened:** Create is cut off.

1. Resize

| Before | After |
| ------ | ----- |
| ![screenshot](/api/artifacts/b2) | ![screenshot](/api/artifacts/a2)<br>![screenshot](/api/artifacts/a3)<br>Upright and sideways. |

## 3. Admin reset — ⏸️ NOT RUN

**Why:** No admin account.

1. Log in

| Before | After |
| ------ | ----- |
| _n/a: did not exist before the change._ | _No screenshot._ |

## Setup

- **After:** npm run dev
`;

describe('proofLayout', () => {
  const layout = proofLayout(REPORT)!;

  it('finds every test with its number, plain title and verdict', () => {
    expect(layout.tests.map((t) => [t.n, t.title, t.verdict])).toEqual([
      [1, 'Profile image is a circle', 'PASS'],
      [2, 'Phone layout', 'FAIL'],
      [3, 'Admin reset', 'NOT RUN'],
    ]);
  });

  it('keeps the header but drops the summary table, and keeps what follows the tests', () => {
    expect(layout.head).toContain('# Verification 3 — g');
    expect(layout.head).toContain('**Result:** 1 PASS');
    expect(layout.head).not.toContain('| # |');
    expect(layout.tail).toBe('## Setup\n\n- **After:** npm run dev');
  });

  it('separates the why line, the steps and the screen-text dumps', () => {
    const [pass, fail, notRun] = layout.tests;
    expect(pass.why).toBe('');
    expect(pass.steps).toBe('1. Open\n2. Check \\| it');
    expect(pass.dumps).toContain('**After (text):**');
    expect(pass.dumps).toContain('Profile\n[Save]');
    expect(pass.other).toBe('');
    expect(fail.why).toBe('**What happened:** Create is cut off.');
    expect(fail.steps).toBe('1. Resize');
    expect(fail.dumps).toBe('');
    expect(notRun.why).toBe('**Why:** No admin account.');
  });

  it('reads the screenshots and notes of each side', () => {
    const [pass, fail, notRun] = layout.tests;
    expect(pass.before).toEqual({ ids: ['b1'], missing: 0, note: 'Square.' });
    expect(pass.after).toEqual({ ids: ['a1'], missing: 0, note: 'Circle.' });
    expect(fail.before).toEqual({ ids: ['b2'], missing: 0, note: '' });
    expect(fail.after).toEqual({ ids: ['a2', 'a3'], missing: 0, note: 'Upright and sideways.' });
    // A side that did not exist before the change, and one with no screenshot.
    expect(notRun.before).toBeNull();
    expect(notRun.after).toEqual({ ids: [], missing: 0, note: '' });
  });

  it('counts a screenshot that points at no stored file as missing', () => {
    const md = '## 1. T — ✅ PASS\n\n| Before | After |\n| --- | --- |\n| ![s](.ship/g/verify/1-before.png) | ![s](/api/artifacts/a) |\n| ![s](/api/artifacts/b) | _No screenshot._ |';
    const [t] = proofLayout(md)!.tests;
    expect(t.before).toEqual({ ids: ['b'], missing: 1, note: '' });
    expect(t.after).toEqual({ ids: ['a'], missing: 0, note: '' });
  });

  it('reads an older report with ### test headings and keeps text it does not know', () => {
    const md =
      '## Verify report\n\n**Result: 1 PASS**\n\n### 1. Board and card — ✅ PASS\n\nScreenshots taken at 390×844.\n\n| Before | After |\n| --- | --- |\n| ![x](/api/artifacts/b) | ![y](/api/artifacts/a) |\n\n#### A detail\n\nMore.';
    const layout = proofLayout(md)!;
    expect(layout.head).toBe('## Verify report\n\n**Result: 1 PASS**');
    const [t] = layout.tests;
    expect([t.n, t.title, t.verdict]).toEqual([1, 'Board and card', 'PASS']);
    expect(t.other).toBe('Screenshots taken at 390×844.\n\n#### A detail\n\nMore.');
    expect(t.before?.ids).toEqual(['b']);
    expect(t.after.ids).toEqual(['a']);
    expect(layout.tail).toBe('');
  });

  it('ends the tests at a heading as high as theirs that is not a test', () => {
    const layout = proofLayout('### 1. A — ✅ PASS\n\nx\n\n## Notes\n\ny')!;
    expect(layout.tests[0].other).toBe('x');
    expect(layout.tail).toBe('## Notes\n\ny');
  });

  it('returns null for a report without the per-test layout', () => {
    expect(proofLayout('# Verify\n\nGreeting present. PASS\n\n| Before | After |\n| ------ | ----- |\n| ![screenshot](proof.png) | ![screenshot](gone.png) |')).toBeNull();
    expect(proofLayout('# 1. A title — ✅ PASS')).toBeNull(); // a level-1 heading is not a test
    expect(proofLayout('## 1. No verdict here')).toBeNull();
    expect(proofLayout('')).toBeNull();
    expect(proofLayout(undefined)).toBeNull();
  });
});
