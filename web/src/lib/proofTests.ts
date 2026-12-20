import { proofArtifactId } from './proof';

/** A test's verdict as the verify report writes it. */
export type Verdict = 'PASS' | 'FAIL' | 'NOT RUN';

/** One side (Before or After) of a test. */
export interface Side {
  /** Artifact ids of the side's screenshots, in report order. */
  ids: string[];
  /** Screenshots the report shows that point at no stored file. */
  missing: number;
  /** The side's short note (HTML), or ''. */
  note: string;
}

/** One test of a proof, cut out of its rendered report. */
export interface ProofTest {
  n: number;
  title: string;
  verdict: Verdict;
  /** The "Why" / "What happened" line (HTML), or ''. */
  why: string;
  /** The numbered steps (HTML), or ''. */
  steps: string;
  /** Screen-text dumps (HTML), hidden with the steps, or ''. */
  dumps: string;
  /** Anything else under the test (HTML), shown as it is, or ''. */
  other: string;
  /** null when the side did not exist before the change. */
  before: Side | null;
  after: Side;
}

/** A report with the per-test layout: what comes before the tests, the tests, what comes after. */
export interface ProofLayout {
  head: string;
  tests: ProofTest[];
  tail: string;
}

const TEST_HEADING = /^(\d+)\.\s+(.+?)\s+—\s+(?:\S+\s+)?(PASS|FAIL|NOT RUN)$/u;

function outer(nodes: Element[]): string {
  return nodes.map((n) => n.outerHTML).join('');
}

function side(cells: Element[]): Side {
  const s: Side = { ids: [], missing: 0, note: '' };
  const notes: string[] = [];
  for (const cell of cells) {
    const clone = cell.cloneNode(true) as Element;
    for (const img of Array.from(clone.querySelectorAll('img'))) {
      const id = proofArtifactId(img.getAttribute('src'));
      if (id) s.ids.push(id);
      else s.missing++;
      img.remove();
    }
    for (const em of Array.from(clone.querySelectorAll('em'))) {
      // "_No screenshot._" and "_n/a: …_" say what the empty side already shows.
      if (/^(no screenshot|n\/a)/i.test(em.textContent ?? '')) em.remove();
    }
    const html = clone.innerHTML.replace(/^(\s*<br\s*\/?>\s*)+|(\s*<br\s*\/?>\s*)+$/gi, '').trim();
    if (html) notes.push(html);
  }
  s.note = notes.join('<br>');
  return s;
}

function sides(table: Element): { before: Side | null; after: Side } | null {
  const head = Array.from(table.querySelectorAll('thead th')).map((th) => th.textContent?.trim().toLowerCase());
  if (head.length !== 2 || head[0] !== 'before' || head[1] !== 'after') return null;
  const rows = Array.from(table.querySelectorAll('tbody tr')).map((tr) => Array.from(tr.children));
  const na = rows.length > 0 && rows.every((r) => /^n\/a/i.test(r[0]?.textContent?.trim() ?? ''));
  return { before: na ? null : side(rows.map((r) => r[0]).filter(Boolean)), after: side(rows.map((r) => r[1]).filter(Boolean)) };
}

/**
 * Cuts a rendered proof report into its tests, or returns null when the
 * report has no per-test layout (an older proof), so it is shown as it is.
 */
export function proofLayout(html: string): ProofLayout | null {
  const root = document.createElement('template');
  root.innerHTML = html;
  const nodes = Array.from(root.content.children);
  const tests: ProofTest[] = [];
  const head: Element[] = [];
  const tail: Element[] = [];
  let cur: { t: ProofTest; level: string; other: Element[]; dumps: Element[] } | null = null;
  const finish = () => {
    if (!cur) return;
    cur.t.other = outer(cur.other);
    cur.t.dumps = outer(cur.dumps);
    tests.push(cur.t);
    cur = null;
  };
  for (let i = 0; i < nodes.length; i++) {
    const el = nodes[i];
    const m = /^H[23]$/.test(el.tagName) ? TEST_HEADING.exec(el.textContent?.trim() ?? '') : null;
    if (m) {
      finish();
      cur = {
        t: { n: +m[1], title: m[2], verdict: m[3] as Verdict, why: '', steps: '', dumps: '', other: '', before: null, after: { ids: [], missing: 0, note: '' } },
        level: el.tagName,
        other: [],
        dumps: [],
      };
      continue;
    }
    if (!cur) {
      if (tests.length) tail.push(el);
      else head.push(el);
      continue;
    }
    const c = cur as { t: ProofTest; level: string; other: Element[]; dumps: Element[] };
    if (/^H[1-6]$/.test(el.tagName) && el.tagName <= c.level) {
      finish();
      tail.push(el);
      continue;
    }
    const strong = el.tagName === 'P' ? el.querySelector(':scope > strong:first-child')?.textContent?.trim() ?? '' : '';
    if (/^(why|what happened):$/i.test(strong) && !c.t.why) c.t.why = el.innerHTML;
    else if (el.tagName === 'OL' && !c.t.steps) c.t.steps = el.outerHTML;
    else if (/\(text\):$/i.test(strong) && nodes[i + 1]?.tagName === 'PRE') c.dumps.push(el, nodes[++i]);
    else if (el.tagName === 'TABLE' && sides(el)) Object.assign(c.t, sides(el));
    else c.other.push(el);
  }
  finish();
  return tests.length ? { head: outer(head), tests, tail: outer(tail) } : null;
}

/** Every screenshot of the proof in report order, with its test and side. */
export interface Shot {
  id: string;
  test: ProofTest;
  side: 'Before' | 'After';
}

export function proofShots(tests: ProofTest[]): Shot[] {
  return tests.flatMap((t) => [
    ...(t.before?.ids ?? []).map((id) => ({ id, test: t, side: 'Before' as const })),
    ...t.after.ids.map((id) => ({ id, test: t, side: 'After' as const })),
  ]);
}
