// The Manager panel: open or closed, which conversation each project shows, and half-typed messages.
// It lives outside the routes, so moving between screens never touches it.

const OPEN = 'sm-manager-open';

/** The media query under which the panel sits beside or over the page instead of being a phone sheet. */
export const WIDE_QUERY = '(min-width: 900px)';

export const isWide = () => matchMedia(WIDE_QUERY).matches;

function readOpen(): boolean {
  try {
    return isWide() && localStorage.getItem(OPEN) === '1';
  } catch {
    return false;
  }
}

class ManagerPanel {
  open = $state(readOpen());
  /** The conversation each project's panel shows; none means its list. */
  conversations = $state<Record<number, number | undefined>>({});
  /** Half-typed messages, by `p<project>` for a new conversation or `c<conversation>`. */
  texts = $state<Record<string, string>>({});

  set(open: boolean) {
    this.open = open;
    try {
      localStorage.setItem(OPEN, open ? '1' : '0');
    } catch {
      // storage unavailable
    }
  }

  /** Shows a conversation of the project, or its list. */
  show(projectId: number, conversationId?: number) {
    this.conversations[projectId] = conversationId;
    this.set(true);
  }
}

export const managerPanel = new ManagerPanel();
