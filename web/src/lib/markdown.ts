import DOMPurify from 'dompurify';
import { Marked } from 'marked';

const marked = new Marked({ gfm: true, breaks: false, async: false });
// For text people type in a plain box: a single line break stays a line break.
const markedBreaks = new Marked({ gfm: true, breaks: true, async: false });

let hooked = false;

/**
 * Renders untrusted markdown to sanitized HTML; links open in a new tab,
 * except those to a screen of this app.
 * With `breaks`, a single line break renders as a line break.
 */
export function renderMarkdown(src: string | undefined, { breaks = false }: { breaks?: boolean } = {}): string {
  if (!src) return '';
  if (!hooked) {
    DOMPurify.addHook('afterSanitizeAttributes', (node) => {
      if (node.tagName !== 'A') return;
      // The Manager links tickets by their full address.
      const a = node as HTMLAnchorElement;
      if (a.hash.startsWith('#/') && a.origin === location.origin && a.pathname === location.pathname) a.setAttribute('href', a.hash);
      if (!(node.getAttribute('href') ?? '').startsWith('#')) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer');
      }
    });
    hooked = true;
  }
  const html = (breaks ? markedBreaks : marked).parse(src) as string;
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true }, FORBID_TAGS: ['style', 'form', 'input'] });
}

/**
 * Turns bare ticket mentions (#12) into in-app links to the ticket. Mentions
 * already inside a markdown link ([#12](…)), a URL (…/#/p) or code are left
 * as they are.
 */
export function linkTickets(md: string, projectId: number): string {
  return md
    .split(/(```[\s\S]*?```|`[^`\n]*`)/)
    .map((part, i) => (i % 2 ? part : part.replace(/(^|[^[\w/&#])#(\d+)\b(?!\])/g, `$1[#$2](#/p/${projectId}/t/$2)`)))
    .join('');
}
