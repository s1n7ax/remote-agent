import { ensureSyntaxTree, LanguageDescription } from '@codemirror/language';
import { EditorState, type Transaction } from '@codemirror/state';
import { keymap, type EditorView, type KeyBinding } from '@codemirror/view';
import { highlightTree } from '@lezer/highlight';
import { describe, expect, it } from 'vitest';
import { codeLanguages, editorExtensions, markdownHighlighter, markdownSupport, markupDecorations } from './liveMarkdown';

function parsed(doc: string): EditorState {
  const state = EditorState.create({ doc, extensions: [markdownSupport()] });
  expect(ensureSyntaxTree(state, state.doc.length, 5000)).toBeTruthy();
  return state;
}

/** The text as the editor shows it, with `activeLines` (1-based) being edited. */
function shown(doc: string, activeLines: number[] = []): string {
  const state = parsed(doc);
  const set = markupDecorations(state, (n) => activeLines.includes(n));
  let out = '';
  let pos = 0;
  for (let it = set.iter(); it.value; it.next()) {
    if (it.from === it.to) continue; // line styling
    if (!it.value.point) continue; // inline styling
    out += doc.slice(pos, it.from) + ((it.value.spec.widget as { text?: string } | undefined)?.text ?? '');
    pos = it.to;
  }
  return out + doc.slice(pos);
}

/** The classes on each line, by line number. */
function lineClasses(doc: string): Record<number, string> {
  const state = parsed(doc);
  const set = markupDecorations(state, () => false);
  const lines: Record<number, string> = {};
  for (let it = set.iter(); it.value; it.next()) {
    if (it.from !== it.to) continue; // only line styling sits at a single point
    const n = state.doc.lineAt(it.from).number;
    lines[n] = [lines[n], it.value.spec.class].filter(Boolean).join(' ');
  }
  return lines;
}

describe('markupDecorations', () => {
  it('shows a heading as a heading and hides its # off the edited line', () => {
    expect(shown('# Hello')).toBe('Hello');
    expect(shown('# Hello', [1])).toBe('# Hello');
    expect(shown('## Hello ##')).toBe('Hello');
    expect(shown('# #')).toBe('');
    expect(lineClasses('# Hello\n## Two\ntext')).toEqual({ 1: 'cm-md-h1', 2: 'cm-md-h2' });
  });

  it('reveals the symbols only on the lines being edited', () => {
    expect(shown('# A\n# B\n**c**', [2])).toBe('A\n# B\nc');
    expect(shown('# A\n# B\n**c**', [1, 3])).toBe('# A\nB\n**c**');
  });

  it('hides inline symbols', () => {
    expect(shown('**bold**, *it*, ~~gone~~, `code` and \\*')).toBe('bold, it, gone, code and *');
  });

  it('leaves unfinished markdown as typed', () => {
    expect(shown('**bold and `code')).toBe('**bold and `code');
  });

  it('shows only the text of a link, and leaves [text] that is no link', () => {
    expect(shown('see [docs](https://example.com "Docs") and [WIP]')).toBe('see docs and [WIP]');
    expect(shown('<https://example.com>')).toBe('https://example.com');
  });

  it('shows bullets as dots and keeps numbers', () => {
    expect(shown('- one\n- two\n\n1. first')).toBe('• one\n• two\n\n1. first');
  });

  it('hides quote marks and styles the quoted lines', () => {
    expect(shown('> quoted\n> more')).toBe('quoted\nmore');
    expect(lineClasses('> quoted\n> more')).toEqual({ 1: 'cm-md-quote', 2: 'cm-md-quote' });
  });

  it('shows a fenced block as a code block with its language and hides the fences', () => {
    const doc = '```js\nlet a = 1\n```';
    expect(shown(doc)).toBe('js\nlet a = 1\n');
    expect(shown(doc, [1])).toBe('```js\nlet a = 1\n');
    expect(shown(doc, [3])).toBe('js\nlet a = 1\n```');
    expect(lineClasses(doc)).toEqual({
      1: 'cm-md-codeblock cm-md-codeblock-first',
      2: 'cm-md-codeblock',
      3: 'cm-md-codeblock cm-md-codeblock-last',
    });
    // Markdown inside a code block stays as typed.
    expect(shown('```\n# not a heading\n```')).toBe('\n# not a heading\n');
  });

  it('keeps single line breaks and a rule', () => {
    expect(shown('one\ntwo')).toBe('one\ntwo');
    expect(shown('a\n\n***\n\nb')).toBe('a\n\n\n\nb');
  });

  it('never changes the text itself', () => {
    const doc = '# Hello\n\n**bold** `code`\n\n```js\nconst a = 1\n```';
    expect(parsed(doc).doc.toString()).toBe(doc);
  });
});

describe('editorExtensions', () => {
  const bindings = (state: EditorState): readonly KeyBinding[] => state.facet(keymap).flat();

  it('makes Enter and Shift+Enter a plain line break, even in code', async () => {
    await LanguageDescription.matchLanguageName(codeLanguages, 'js', true)!.load();
    for (const [doc, at] of [
      ['```js\nfunction f() {\n```', 'function f() {'],
      ['- item', '- item'],
      ['> quote', '> quote'],
    ]) {
      const pos = doc.indexOf(at) + at.length;
      const start = EditorState.create({ doc, selection: { anchor: pos }, extensions: editorExtensions('Idea') });
      ensureSyntaxTree(start, doc.length, 5000);
      const enter = bindings(start).find((b) => b.key === 'Enter')!;
      for (const run of [enter.run!, enter.shift!]) {
        let state = start;
        // Enter's commands only use the state and dispatch of the view they get.
        const target = { state, dispatch: (tr: Transaction) => (state = tr.state) } as unknown as EditorView;
        expect(run(target)).toBe(true);
        expect(state.doc.toString()).toBe(doc.slice(0, pos) + '\n' + doc.slice(pos));
      }
    }
  });

  it('leaves Escape to the page', () => {
    expect(bindings(EditorState.create({ extensions: editorExtensions('Idea') })).filter((b) => b.key === 'Escape')).toEqual([]);
  });
});

describe('codeLanguages', () => {
  it('matches the common names after a fence', () => {
    const names = Object.fromEntries(
      ['js', 'ts', 'tsx', 'go', 'py', 'bash', 'sh', 'json', 'html', 'css', 'sql', 'yaml', 'yml', 'md'].map((n) => [
        n,
        LanguageDescription.matchLanguageName(codeLanguages, n, true)?.name,
      ]),
    );
    expect(names).toEqual({
      js: 'JavaScript',
      ts: 'TypeScript',
      tsx: 'TSX',
      go: 'Go',
      py: 'Python',
      bash: 'Shell',
      sh: 'Shell',
      json: 'JSON',
      html: 'HTML',
      css: 'CSS',
      sql: 'SQL',
      yaml: 'YAML',
      yml: 'YAML',
      md: 'Markdown',
    });
    expect(LanguageDescription.matchLanguageName(codeLanguages, 'brainfuck', true)).toBeNull();
  });

  it('loads every language', async () => {
    for (const d of codeLanguages) expect((await d.load()).language).toBeTruthy();
  });

  it('colours the code in a js block', async () => {
    await LanguageDescription.matchLanguageName(codeLanguages, 'js', true)!.load();
    const doc = '```js\nconst greeting = "hi" // say it\n```';
    const state = parsed(doc);
    const classes: Record<string, string> = {};
    highlightTree(ensureSyntaxTree(state, doc.length, 5000)!, markdownHighlighter, (from, to, cls) => {
      classes[doc.slice(from, to)] = cls;
    });
    expect(classes['const']).toContain('cm-tok-keyword');
    expect(classes['"hi"']).toContain('cm-tok-string');
    expect(classes['// say it']).toContain('cm-tok-comment');
  });
});
