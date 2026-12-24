// Cuts a proof's report into its tests, so the Proof tab can show each test
// as a card. Works on the report's markdown, as skills/verify/scripts/report.py
// writes it: one `## N. Title — ✅ PASS` heading per test, with its "Why" or
// "What happened" line, its numbered steps, a Before | After table and the
// `**Before (text):**` screen-text dumps under it. Every fragment stays
// markdown; the caller renders (and sanitizes) it.
import { Marked, type Token, type Tokens } from 'marked';
import { proofArtifactId } from './proof';

/** A test's verdict as the verify report writes it. */
export type Verdict = 'PASS' | 'FAIL' | 'NOT RUN';

/** One side (Before or After) of a test. */
export interface Side {
  /** Artifact ids of the side's screenshots, in report order. */
  ids: string[];
  /** Screenshots the report shows that point at no stored file. */
  missing: number;
  /** The side's short note (markdown), or ''. */
  note: string;
}

/** One test of a proof. Every text field is markdown, or '' when the report has none. */
export interface ProofTest {
  n: number;
  /** Plain text, without the number and the verdict. */
  title: string;
  verdict: Verdict;
  /** The "Why" / "What happened" line. */
  why: string;
  /** The numbered steps. */
  steps: string;
  /** Screen-text dumps, hidden together with the steps. */
  dumps: string;
  /** Anything else under the test, shown as it is. */
  other: string;
  /** null when the screen did not exist before the change. */
  before: Side | null;
  after: Side;
}

/** A report with the per-test layout: what comes before the tests (markdown), the tests, what comes after (markdown). */
export interface ProofLayout {
  head: string;
  tests: ProofTest[];
  tail: string;
}

const lexer = new Marked({ gfm: true, breaks: false, async: false });

const TEST_HEADING = /^(\d+)\.\s+(.+?)\s+—\s+(?:\S+\s+)?(PASS|FAIL|NOT RUN)$/u;

/** The text a reader sees in inline tokens: no markup, no images. */
function plain(tokens: Token[] | undefined): string {
  return (tokens ?? [])
    .map((t: Tokens.Generic) => {
      if (t.type === 'image' || t.type === 'html') return '';
      if (t.tokens) return plain(t.tokens);
      return typeof t.text === 'string' ? t.text : '';
    })
    .join('');
}

/** The markdown of block tokens, one blank line between blocks. */
const blocks = (tokens: Token[]): string =>
  tokens
    .filter((t) => t.type !== 'space')
    .map((t) => t.raw.replace(/^\n+|\s+$/g, ''))
    .join('\n\n');

/** The bold label a paragraph starts with ("Why:", "After (text):"), or ''. */
function label(t: Token): string {
  if (t.type !== 'paragraph') return '';
  const first = (t as Tokens.Paragraph).tokens[0];
  return first?.type === 'strong' ? plain(first.tokens).trim() : '';
}

function side(cells: Tokens.TableCell[]): Side {
  const s: Side = { ids: [], missing: 0, note: '' };
  const notes: string[] = [];
  for (const cell of cells) {
    const rest: Token[] = [];
    for (const t of cell.tokens) {
      if (t.type === 'image') {
        const id = proofArtifactId((t as Tokens.Image).href);
        if (id) s.ids.push(id);
        else s.missing++;
      } else if (t.type === 'em' && /^(no screenshot|n\/a)/i.test(plain(t.tokens))) {
        // "_No screenshot._" and "_n/a: …_" say what the empty side already shows.
      } else rest.push(t);
    }
    const note = rest
      .map((t) => t.raw)
      .join('')
      .replace(/^(\s*<br\s*\/?>\s*)+|(\s*<br\s*\/?>\s*)+$/gi, '')
      .trim();
    if (note) notes.push(note);
  }
  s.note = notes.join('<br>');
  return s;
}

/** The Before and After sides of a `| Before | After |` table, or null for any other table. */
function sides(table: Tokens.Table): { before: Side | null; after: Side } | null {
  const head = table.header.map((c) => plain(c.tokens).trim().toLowerCase());
  if (head.length !== 2 || head[0] !== 'before' || head[1] !== 'after') return null;
  const na = table.rows.length > 0 && table.rows.every((r) => /^n\/a/i.test(plain(r[0]?.tokens).trim()));
  return {
    before: na ? null : side(table.rows.map((r) => r[0]).filter(Boolean)),
    after: side(table.rows.map((r) => r[1]).filter(Boolean)),
  };
}

/** The index of the first block after tokens[i], skipping blank lines. */
function nextBlock(tokens: Token[], i: number): number {
  let j = i + 1;
  while (tokens[j]?.type === 'space') j++;
  return j;
}

/** The summary table at the top of a report (`| # | Test | Verdict |`): every test card already shows it. */
function isSummary(t: Token): boolean {
  return t.type === 'table' && plain((t as Tokens.Table).header[0]?.tokens).trim() === '#';
}

/**
 * Cuts a proof report into its tests, or returns null when the report has no
 * per-test layout (an older proof), so it is shown as it is.
 */
export function proofLayout(md: string | undefined): ProofLayout | null {
  if (!md) return null;
  const tokens = lexer.lexer(md);
  const tests: ProofTest[] = [];
  const head: Token[] = [];
  const tail: Token[] = [];
  let cur: { t: ProofTest; depth: number; other: Token[]; dumps: Token[] } | null = null;
  const finish = () => {
    if (!cur) return;
    cur.t.other = blocks(cur.other);
    cur.t.dumps = blocks(cur.dumps);
    tests.push(cur.t);
    cur = null;
  };
  for (let i = 0; i < tokens.length; i++) {
    const tok = tokens[i];
    const heading = tok.type === 'heading' ? (tok as Tokens.Heading) : null;
    const m = heading && (heading.depth === 2 || heading.depth === 3) ? TEST_HEADING.exec(plain(heading.tokens).trim()) : null;
    if (heading && m) {
      finish();
      cur = {
        t: { n: +m[1], title: m[2], verdict: m[3] as Verdict, why: '', steps: '', dumps: '', other: '', before: null, after: { ids: [], missing: 0, note: '' } },
        depth: heading.depth,
        other: [],
        dumps: [],
      };
      continue;
    }
    if (!cur) {
      if (tests.length) tail.push(tok);
      else if (!isSummary(tok)) head.push(tok);
      continue;
    }
    // A heading as high as the tests' that is not a test ends them (## Setup).
    if (heading && heading.depth <= cur.depth) {
      finish();
      tail.push(tok);
      continue;
    }
    const c = cur;
    const lbl = label(tok);
    const table = tok.type === 'table' ? sides(tok as Tokens.Table) : null;
    if (/^(why|what happened):$/i.test(lbl) && !c.t.why) c.t.why = blocks([tok]);
    else if (tok.type === 'list' && (tok as Tokens.List).ordered && !c.t.steps) c.t.steps = blocks([tok]);
    else if (/\(text\):$/i.test(lbl) && tokens[nextBlock(tokens, i)]?.type === 'code') {
      i = nextBlock(tokens, i);
      c.dumps.push(tok, tokens[i]);
    } else if (table) Object.assign(c.t, table);
    else c.other.push(tok);
  }
  finish();
  return tests.length ? { head: blocks(head), tests, tail: blocks(tail) } : null;
}
