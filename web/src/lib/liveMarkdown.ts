// The live markdown editor: the text formats as you type it, and the markdown
// symbols (`#`, `**`, the ``` fences…) are hidden except on the line you are
// editing. The editor only changes how the text looks: the document is always
// exactly the text you typed.
import { history, historyKeymap, defaultKeymap, insertNewline } from '@codemirror/commands';
import { markdown, markdownLanguage } from '@codemirror/lang-markdown';
import { LanguageDescription, LanguageSupport, StreamLanguage, syntaxHighlighting, syntaxTree } from '@codemirror/language';
import { EditorState, Prec, type Extension, type Range } from '@codemirror/state';
import {
  Decoration,
  EditorView,
  ViewPlugin,
  WidgetType,
  keymap,
  placeholder as placeholderText,
  type DecorationSet,
  type ViewUpdate,
} from '@codemirror/view';
import { tagHighlighter, tags } from '@lezer/highlight';
import type { SyntaxNode } from '@lezer/common';

/**
 * The languages a fenced code block is coloured for, matched by the name after
 * the fence (```js). Each one loads only when a block first names it; any other
 * name shows as a plain code block.
 */
export const codeLanguages: LanguageDescription[] = [
  lang('JavaScript', ['js', 'javascript', 'mjs', 'cjs', 'node'], () => import('@codemirror/lang-javascript').then((m) => m.javascript())),
  lang('JSX', ['jsx'], () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true }))),
  lang('TypeScript', ['ts', 'typescript', 'mts', 'cts'], () => import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true }))),
  lang('TSX', ['tsx'], () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true, typescript: true }))),
  lang('Go', ['go', 'golang'], () => import('@codemirror/lang-go').then((m) => m.go())),
  lang('Python', ['py', 'python'], () => import('@codemirror/lang-python').then((m) => m.python())),
  lang('Shell', ['sh', 'bash', 'shell', 'zsh', 'console'], () =>
    import('@codemirror/legacy-modes/mode/shell').then((m) => new LanguageSupport(StreamLanguage.define(m.shell))),
  ),
  lang('JSON', ['json', 'jsonc'], () => import('@codemirror/lang-json').then((m) => m.json())),
  lang('HTML', ['html', 'htm'], () => import('@codemirror/lang-html').then((m) => m.html())),
  lang('CSS', ['css'], () => import('@codemirror/lang-css').then((m) => m.css())),
  lang('SQL', ['sql'], () => import('@codemirror/lang-sql').then((m) => m.sql())),
  lang('YAML', ['yaml', 'yml'], () => import('@codemirror/lang-yaml').then((m) => m.yaml())),
  lang('Markdown', ['md', 'markdown'], async () => markdown({ base: markdownLanguage })),
];

function lang(name: string, alias: string[], load: () => Promise<LanguageSupport>): LanguageDescription {
  return LanguageDescription.of({ name, alias, load });
}

/** The editor's markdown language: GitHub's flavour, never rewriting what you type or paste. */
export function markdownSupport(): LanguageSupport {
  return markdown({ base: markdownLanguage, codeLanguages, addKeymap: false, pasteURLAsLink: false, completeHTMLTags: false });
}

/** Shows a short text in place of hidden markdown: a bullet, a code block's language. */
class TextWidget extends WidgetType {
  constructor(
    readonly text: string,
    readonly className: string,
  ) {
    super();
  }
  eq(other: TextWidget): boolean {
    return other.text === this.text && other.className === this.className;
  }
  toDOM(): HTMLElement {
    const el = document.createElement('span');
    el.className = this.className;
    el.textContent = this.text;
    return el;
  }
  ignoreEvent(): boolean {
    return false;
  }
}

const hide = Decoration.replace({});
const bullet = Decoration.replace({ widget: new TextWidget('•', 'cm-md-bullet') });
const rule = Decoration.replace({ widget: new TextWidget('', 'cm-md-hr') });
const inlineCode = Decoration.mark({ class: 'cm-md-code' });
const lineClass = (cls: string) => Decoration.line({ class: cls });

/**
 * The decorations that format the markdown. Markdown symbols are hidden on
 * every line for which `active(line)` is false; the styling (heading size,
 * code blocks, quotes) shows on every line.
 */
export function markupDecorations(state: EditorState, active: (line: number) => boolean): DecorationSet {
  const doc = state.doc;
  const out: Range<Decoration>[] = [];
  const lineNo = (pos: number) => doc.lineAt(pos).number;
  /** Hides [a, b) when it sits on one line that is not being edited. */
  const hideRange = (a: number, b: number, deco = hide) => {
    if (a >= b) return;
    const line = lineNo(a);
    if (line !== lineNo(b) || active(line)) return;
    out.push(deco.range(a, b));
  };
  const linesOf = (a: number, b: number, cls: string) => {
    for (let n = lineNo(a), last = lineNo(b); n <= last; n++) out.push(lineClass(cls).range(doc.line(n).from));
  };
  /** The end of the spaces and tabs from `pos`, on the same line. */
  const spacesAfter = (pos: number) => {
    let end = pos;
    while (end < doc.length && /[ \t]/.test(doc.sliceString(end, end + 1))) end++;
    return end;
  };

  syntaxTree(state).iterate({
    enter: (ref) => {
      const node = ref.node;
      const name = ref.name;
      const atx = /^ATXHeading(\d)$/.exec(name);
      if (atx) {
        out.push(lineClass(`cm-md-h${atx[1]}`).range(doc.lineAt(node.from).from));
        let openEnd = node.from;
        for (const mark of node.getChildren('HeaderMark')) {
          if (mark.from === node.from) {
            openEnd = spacesAfter(mark.to);
            hideRange(mark.from, openEnd);
          } else {
            // A closing `##` goes with the spaces before it, up to what the opening one hid.
            let start = mark.from;
            while (start > openEnd && /[ \t]/.test(doc.sliceString(start - 1, start))) start--;
            hideRange(start, mark.to);
          }
        }
        return;
      }
      const setext = /^SetextHeading(\d)$/.exec(name);
      if (setext) {
        const mark = node.getChild('HeaderMark');
        const textEnd = mark ? doc.line(Math.max(lineNo(node.from), lineNo(mark.from) - 1)).from : node.to;
        linesOf(node.from, textEnd, `cm-md-h${setext[1]}`);
        if (mark) hideRange(mark.from, mark.to);
        return;
      }
      switch (name) {
        case 'EmphasisMark':
        case 'StrikethroughMark':
          hideRange(node.from, node.to);
          return;
        case 'Escape':
          hideRange(node.from, node.from + 1);
          return;
        case 'InlineCode':
          out.push(inlineCode.range(node.from, node.to));
          for (const mark of node.getChildren('CodeMark')) hideRange(mark.from, mark.to);
          return false;
        case 'FencedCode':
        case 'CodeBlock':
          fence(node);
          return false;
        case 'Link':
        case 'Image':
          link(node);
          return;
        case 'Autolink':
          for (const mark of node.getChildren('LinkMark')) hideRange(mark.from, mark.to);
          return false;
        case 'Blockquote':
          linesOf(node.from, node.to, 'cm-md-quote');
          return;
        case 'QuoteMark':
          hideRange(node.from, doc.sliceString(node.to, node.to + 1) === ' ' ? node.to + 1 : node.to);
          return;
        case 'ListMark':
          if (node.parent?.parent?.name === 'BulletList') hideRange(node.from, node.to, bullet);
          return;
        case 'HorizontalRule':
          hideRange(node.from, node.to, rule);
          return;
      }
    },
  });

  /** A code block: code styling on every line, the fences hidden off their line. */
  function fence(node: SyntaxNode) {
    const first = lineNo(node.from);
    const last = lineNo(node.to);
    for (let n = first; n <= last; n++) {
      const cls = ['cm-md-codeblock'];
      if (n === first) cls.push('cm-md-codeblock-first');
      if (n === last) cls.push('cm-md-codeblock-last');
      out.push(lineClass(cls.join(' ')).range(doc.line(n).from));
    }
    if (node.name !== 'FencedCode') return;
    const marks = node.getChildren('CodeMark');
    const open = marks[0];
    if (open) {
      const info = node.getChild('CodeInfo');
      const label = info ? doc.sliceString(info.from, info.to) : '';
      const end = doc.lineAt(open.from).to;
      hideRange(open.from, end, label ? Decoration.replace({ widget: new TextWidget(label, 'cm-md-lang') }) : hide);
    }
    const close = marks[1];
    if (close) hideRange(close.from, close.to);
  }

  /** `[text](url)`: only the text shows. Reference links (`[text]`) stay as typed. */
  function link(node: SyntaxNode) {
    if (!node.getChild('URL')) return;
    const marks = node.getChildren('LinkMark');
    const open = marks[0];
    const close = marks.find((m) => doc.sliceString(m.from, m.to) === ']');
    if (!open || open.from !== node.from || !close) return;
    if (node.name === 'Image' && close.from === open.to) return; // no alt text: nothing would be left to show
    hideRange(open.from, open.to);
    hideRange(close.from, node.to);
  }

  return Decoration.set(out, true);
}

/** The lines the selection touches, while the editor has focus. */
function editedLines(view: EditorView): (line: number) => boolean {
  if (!view.hasFocus) return () => false;
  const lines = new Set<number>();
  for (const r of view.state.selection.ranges) {
    for (let n = view.state.doc.lineAt(r.from).number, last = view.state.doc.lineAt(r.to).number; n <= last; n++) lines.add(n);
  }
  return (line) => lines.has(line);
}

const livePreview = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = this.build(view);
    }
    update(u: ViewUpdate) {
      if (u.docChanged || u.selectionSet || u.focusChanged || syntaxTree(u.startState) !== syntaxTree(u.state)) {
        this.decorations = this.build(u.view);
      }
    }
    // The whole text at once: ideas and answers are short.
    build(view: EditorView): DecorationSet {
      return markupDecorations(view.state, editedLines(view));
    }
  },
  { decorations: (v) => v.decorations },
);

/** The lines each selection range touches, as a comparable key. */
function selectedLines(state: EditorState): string {
  return state.selection.ranges.map((r) => `${state.doc.lineAt(r.from).number}-${state.doc.lineAt(r.to).number}`).join();
}

/**
 * Keeps the phone's caret where the editor says it is. On Chrome for Android,
 * CodeMirror (since 6.44) stops moving the browser's selection for a second
 * after a tap, so that dragging a selection handle is not cut short. The live
 * preview redraws a line whenever the text changes or the caret enters or
 * leaves it, and that redraw moves the browser's stale selection; CodeMirror
 * then reads it back as a caret move, and what you type next lands somewhere
 * else (type `# Hello`, Enter, `Hi`, and `Hi` lands before `Hello`). So that
 * pause ends as soon as the text, the focus or the edited lines change, which
 * a handle drag inside the edited lines never does.
 */
const syncPhoneSelection = EditorView.updateListener.of((u) => {
  if (u.docChanged || u.focusChanged || (u.selectionSet && selectedLines(u.startState) !== selectedLines(u.state))) {
    // CodeMirror has no public call for this, so this uses an internal one. It
    // does nothing when no pause is on. If a later CodeMirror drops it, the e2e
    // phone typing test fails again.
    (u.view as unknown as { inputState?: { endAndroidSelection?: () => void } }).inputState?.endAndroidSelection?.();
  }
});

/** Stable class names for the formatting and the code colours; the theme styles them. */
export const markdownHighlighter = tagHighlighter([
  { tag: tags.strong, class: 'cm-md-strong' },
  { tag: tags.emphasis, class: 'cm-md-em' },
  { tag: tags.strikethrough, class: 'cm-md-strike' },
  { tag: [tags.link, tags.url], class: 'cm-md-link' },
  { tag: [tags.processingInstruction, tags.labelName, tags.contentSeparator, tags.escape], class: 'cm-md-mark' },
  { tag: tags.keyword, class: 'cm-tok-keyword' },
  { tag: [tags.string, tags.regexp], class: 'cm-tok-string' },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], class: 'cm-tok-number' },
  { tag: tags.comment, class: 'cm-tok-comment' },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], class: 'cm-tok-function' },
  { tag: [tags.typeName, tags.className, tags.namespace], class: 'cm-tok-type' },
  { tag: [tags.propertyName, tags.attributeName], class: 'cm-tok-property' },
  { tag: tags.tagName, class: 'cm-tok-tag' },
  { tag: tags.meta, class: 'cm-tok-meta' },
]);

const theme = EditorView.theme({
  '&': {
    border: '1px solid var(--line-strong)',
    borderRadius: 'var(--r-m)',
    background: 'var(--raised)',
    color: 'var(--ink)',
    fontSize: 'max(16px, 1rem)' /* no iOS zoom */,
  },
  '&.cm-focused': { outline: '2px solid var(--focus)', outlineOffset: '-1px', borderColor: 'transparent' },
  '.cm-scroller': { fontFamily: 'var(--font)', lineHeight: '1.45' },
  '.cm-content': { padding: '10px 12px', minHeight: 'calc(var(--rows, 3) * 1.45em + 20px)', caretColor: 'var(--ink)' },
  '.cm-line': { padding: '0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--ink)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
    background: 'var(--primary-soft)',
  },
  /* Inline, not CodeMirror's inline-block: the browser draws its caret as tall
     as an inline-block, so a placeholder that wraps got a caret through every
     line. Inline, the caret is one line tall and the text still wraps. */
  '.cm-placeholder': { color: 'var(--muted)', display: 'inline', verticalAlign: 'baseline' },
  '.cm-md-h1, .cm-md-h2, .cm-md-h3, .cm-md-h4, .cm-md-h5, .cm-md-h6': { fontWeight: '700', lineHeight: '1.3' },
  '.cm-md-h1': { fontSize: '1.6em' },
  '.cm-md-h2': { fontSize: '1.35em' },
  '.cm-md-h3': { fontSize: '1.17em' },
  '.cm-md-strong': { fontWeight: '700' },
  '.cm-md-em': { fontStyle: 'italic' },
  '.cm-md-strike': { textDecoration: 'line-through' },
  '.cm-md-link': { color: 'var(--primary)' },
  '.cm-md-mark': { color: 'var(--muted)' },
  '.cm-md-quote': { borderLeft: '3px solid var(--line-strong)', paddingLeft: '12px', color: 'var(--ink-2)' },
  '.cm-md-bullet': { color: 'var(--ink-2)' },
  '.cm-md-hr': { display: 'inline-block', width: '100%', verticalAlign: 'middle', borderTop: '1px solid var(--line-strong)' },
  '.cm-md-code': { fontFamily: 'var(--mono)', fontSize: '0.86em', background: 'var(--sunken)', borderRadius: '4px', padding: '1px 3px' },
  '.cm-md-codeblock': { fontFamily: 'var(--mono)', fontSize: '0.86em', background: 'var(--sunken)', padding: '0 12px' },
  '.cm-md-codeblock-first': { borderTopLeftRadius: 'var(--r-m)', borderTopRightRadius: 'var(--r-m)', paddingTop: '6px' },
  '.cm-md-codeblock-last': { borderBottomLeftRadius: 'var(--r-m)', borderBottomRightRadius: 'var(--r-m)', paddingBottom: '6px' },
  '.cm-md-lang': { fontFamily: 'var(--font)', fontSize: '0.85em', color: 'var(--muted)' },
  '.cm-tok-keyword': { color: 'var(--primary)' },
  '.cm-tok-string': { color: 'var(--ok)' },
  '.cm-tok-number': { color: 'var(--pending)' },
  '.cm-tok-comment': { color: 'var(--muted)', fontStyle: 'italic' },
  '.cm-tok-function': { color: 'var(--lamp-waiting)' },
  '.cm-tok-type': { color: 'var(--lamp-ready_for_testing)' },
  '.cm-tok-property': { color: 'var(--attention-ink)' },
  '.cm-tok-tag': { color: 'var(--bad)' },
  '.cm-tok-meta': { color: 'var(--muted)' },
});

export interface MarkdownEditorOptions {
  parent: HTMLElement;
  doc: string;
  /** Names the text box for screen readers. */
  label: string;
  placeholder?: string;
  /** Called with the full text after every change. */
  onchange: (text: string) => void;
  onblur?: () => void;
  /** Runs before the editor's own paste; calling preventDefault skips it. */
  onpaste?: (e: ClipboardEvent) => void;
}

/** The extensions of the live markdown editor, without the callbacks. */
export function editorExtensions(label: string, placeholder?: string): Extension[] {
  return [
    history(),
    // Enter is a plain line break, as in a text box: nothing is added for you.
    // Escape is left to the page, so it still closes the sheet the box is in.
    keymap.of([{ key: 'Enter', run: insertNewline, shift: insertNewline }, ...defaultKeymap.filter((b) => b.key !== 'Escape'), ...historyKeymap]),
    markdownSupport(),
    syntaxHighlighting(markdownHighlighter),
    livePreview,
    syncPhoneSelection,
    theme,
    EditorView.lineWrapping,
    EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'true', autocorrect: 'on', autocapitalize: 'sentences' }),
    placeholder ? placeholderText(placeholder) : [],
  ];
}

/** Mounts a live markdown editor in `parent`. */
export function createMarkdownEditor(o: MarkdownEditorOptions): EditorView {
  return new EditorView({
    parent: o.parent,
    state: EditorState.create({
      doc: o.doc,
      extensions: [
        editorExtensions(o.label, o.placeholder),
        Prec.highest(
          EditorView.domEventHandlers({
            paste: (e) => {
              o.onpaste?.(e);
              return e.defaultPrevented;
            },
            // Dropped files are attachments, never text; the page decides what to do with them.
            drop: (e) => !!e.dataTransfer?.files.length,
          }),
        ),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) o.onchange(u.state.doc.toString());
          if (u.focusChanged && !u.view.hasFocus) o.onblur?.();
        }),
      ],
    }),
  });
}
