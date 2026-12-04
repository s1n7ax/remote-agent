/** The media query the app uses for "desktop": a fine pointer that can hover. */
export const DESKTOP_QUERY = '(hover: hover) and (pointer: fine)';

/**
 * Whether a key press in a multi-line chat box should send the message.
 * Ctrl/Cmd+Enter always sends. On desktop, plain Enter sends too and
 * Shift+Enter adds a new line; on a touch screen plain Enter adds a new line.
 * Enter that confirms an input-method (IME) word never sends; Safari reports
 * that key press with `isComposing` false but `keyCode` 229, so both count.
 */
export function sendsOnKey(
  e: Pick<KeyboardEvent, 'key' | 'shiftKey' | 'ctrlKey' | 'metaKey' | 'altKey' | 'isComposing' | 'keyCode'>,
  desktop: boolean,
): boolean {
  if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return false;
  if (e.ctrlKey || e.metaKey) return true;
  return desktop && !e.shiftKey && !e.altKey;
}
