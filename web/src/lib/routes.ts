// Hash routes: #/p/1/board, #/p/1/t/101/questions, #/settings …
// Plain functions, kept out of router.svelte.ts so they run without the Svelte compiler.

import type { Status } from './types';

export type Route =
  | { name: 'board'; projectId: number }
  /** An empty tab means the ticket's default tab (see defaultTab), picked once the ticket has loaded. */
  | { name: 'ticket'; projectId: number; ticketId: number; tab: string }
  | { name: 'github'; projectId: number }
  | { name: 'schedules'; projectId: number }
  | { name: 'manager'; projectId: number; conversationId?: number }
  /** No tab means the first one (Accounts). */
  | { name: 'settings'; tab?: string }
  /** skill names a skill, or AGENTS.md, Subagents or Commands as ~instructions, ~agents, ~commands (no skill name starts with ~). */
  | { name: 'skills'; skill?: string; file?: string }
  | { name: 'home' };

/** Parses a location hash into a route. */
export function parse(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean).map(decodeURIComponent);
  const [a, b, c, d, e] = parts;
  if (a === 'p' && b && /^\d+$/.test(b)) {
    const projectId = +b;
    if (c === 't' && d && /^\d+$/.test(d)) return { name: 'ticket', projectId, ticketId: +d, tab: e ?? '' };
    if (c === 'github') return { name: 'github', projectId };
    if (c === 'schedules') return { name: 'schedules', projectId };
    if (c === 'manager') return { name: 'manager', projectId, conversationId: d && /^\d+$/.test(d) ? +d : undefined };
    return { name: 'board', projectId };
  }
  if (a === 'settings') return b ? { name: 'settings', tab: b } : { name: 'settings' };
  if (a === 'skills') return { name: 'skills', skill: b, file: parts.slice(2).join('/') || undefined };
  return { name: 'home' };
}

/** Builds a hash link for a route. */
export function href(r: Route): string {
  switch (r.name) {
    case 'board':
      return `#/p/${r.projectId}/board`;
    case 'ticket':
      return `#/p/${r.projectId}/t/${r.ticketId}${r.tab ? '/' + r.tab : ''}`;
    case 'github':
      return `#/p/${r.projectId}/github`;
    case 'schedules':
      return `#/p/${r.projectId}/schedules`;
    case 'manager':
      return r.conversationId ? `#/p/${r.projectId}/manager/${r.conversationId}` : `#/p/${r.projectId}/manager`;
    case 'settings':
      return r.tab ? `#/settings/${r.tab}` : '#/settings';
    case 'skills':
      return r.skill ? `#/skills/${encodeURIComponent(r.skill)}${r.file ? '/' + r.file.split('/').map(encodeURIComponent).join('/') : ''}` : '#/skills';
    case 'home':
      return '#/';
  }
}

/** The tab a ticket opens on when no tab is named: its open questions, its proof while in review, else its log. */
export function defaultTab(status: Status): string {
  if (status === 'needs_input') return 'questions';
  if (status === 'in_review') return 'proof';
  return 'log';
}
