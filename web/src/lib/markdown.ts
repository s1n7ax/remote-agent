import DOMPurify from 'dompurify';
import { Marked } from 'marked';

const marked = new Marked({ gfm: true, breaks: false, async: false });

let hooked = false;

/** Renders untrusted markdown to sanitized HTML; links open in a new tab. */
export function renderMarkdown(src: string | undefined): string {
  if (!src) return '';
  if (!hooked) {
    DOMPurify.addHook('afterSanitizeAttributes', (node) => {
      // In-app links (#/p/…) stay in the app; the rest open a new tab.
      if (node.tagName === 'A' && !(node.getAttribute('href') ?? '').startsWith('#')) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer');
      }
    });
    hooked = true;
  }
  const html = marked.parse(src) as string;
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
    .map((part, i) => (i % 2 ? part : part.replace(/(^|[^[\w/&#])#(\d+)\b(?!\])/g, `$1[#$2](#/p/${projectId}/t/$2/questions)`)))
    .join('');
}
