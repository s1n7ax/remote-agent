// Hash routes: #/p/1/board, #/p/1/t/101/questions, #/settings …
// Plain functions, kept out of router.svelte.ts so they run without the Svelte compiler.

import type { Status } from './types';

export type Route =
  | { name: 'board'; projectId: number }
  | { name: 'backlog'; projectId: number }
  /** An empty tab means the ticket's default tab (see defaultTab), picked once the ticket has loaded. */
  | { name: 'ticket'; projectId: number; ticketId: number; tab: string }
  | { name: 'schedules'; projectId: number }
  /** conversationKey names a conversation the server has not created yet (see the outbox). */
  | { name: 'manager'; projectId: number; conversationId?: number; conversationKey?: string }
  /**
   * No tab means the first one (Accounts). skill and file belong to the Skills tab: skill names a skill, or
   * AGENTS.md, Subagents or Commands as ~instructions, ~agents, ~commands (no skill name starts with ~).
   */
  | { name: 'settings'; tab?: string; skill?: string; file?: string }
  | { name: 'home' };

/** Parses a location hash into a route. */
export function parse(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean).map(decodeURIComponent);
  const [a, b, c, d, e] = parts;
  if (a === 'p' && b && /^\d+$/.test(b)) {
    const projectId = +b;
    if (c === 't' && d && /^\d+$/.test(d)) return { name: 'ticket', projectId, ticketId: +d, tab: e ?? '' };
    if (c === 'backlog') return { name: 'backlog', projectId };
    if (c === 'schedules') return { name: 'schedules', projectId };
    if (c === 'manager') {
      const key = /^new-([0-9a-f]+)$/.exec(d ?? '')?.[1];
      if (key) return { name: 'manager', projectId, conversationKey: key };
      return { name: 'manager', projectId, conversationId: d && /^\d+$/.test(d) ? +d : undefined };
    }
    // Any other page, such as the GitHub tab of older versions, is the board.
    return { name: 'board', projectId };
  }
  // Skills was a page of its own: #/skills/… opens the same thing in Settings.
  if (a === 'skills') return skillsRoute(parts.slice(1));
  if (a === 'settings' && b === 'skills') return skillsRoute(parts.slice(2));
  if (a === 'settings') return b ? { name: 'settings', tab: b } : { name: 'settings' };
  return { name: 'home' };
}

/** The Skills tab of Settings, at the skill and file the rest of a link names. */
function skillsRoute([skill, ...file]: string[]): Route {
  return { name: 'settings', tab: 'skills', skill, file: file.join('/') || undefined };
}

/** Builds a hash link for a route. */
export function href(r: Route): string {
  switch (r.name) {
    case 'board':
      return `#/p/${r.projectId}/board`;
    case 'ticket':
      return `#/p/${r.projectId}/t/${r.ticketId}${r.tab ? '/' + r.tab : ''}`;
    case 'backlog':
      return `#/p/${r.projectId}/backlog`;
    case 'schedules':
      return `#/p/${r.projectId}/schedules`;
    case 'manager':
      if (r.conversationKey) return `#/p/${r.projectId}/manager/new-${r.conversationKey}`;
      return r.conversationId ? `#/p/${r.projectId}/manager/${r.conversationId}` : `#/p/${r.projectId}/manager`;
    case 'settings':
      return ['#/settings', r.tab, r.skill && encodeURIComponent(r.skill), r.file?.split('/').map(encodeURIComponent).join('/')].filter(Boolean).join('/');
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
