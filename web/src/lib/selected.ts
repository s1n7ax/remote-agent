// The selected text and where it is on the screen, on the page or in a text field.

import type { Box } from './place';

export interface Selected {
  text: string;
  /** The text field, or the closest element around the whole selection. */
  within: Element;
  /** Whether it was made upwards or to the left, so its moving end is the start. */
  backward: boolean;
  /** The selected text's boxes in reading order, in window coordinates; they follow every scroll. */
  rects(): Box[];
}

type Field = HTMLTextAreaElement | HTMLInputElement;

/** The current selection: inside a text field when the focus is in one, else on the page. */
export function currentSelection(): Selected | null {
  const el = document.activeElement;
  if ((el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement) && el.selectionStart !== null && el.selectionEnd !== null && el.selectionStart !== el.selectionEnd) {
    return inField(el, el.selectionStart, el.selectionEnd);
  }
  const s = window.getSelection();
  if (!s?.rangeCount) return null;
  const range = s.getRangeAt(0);
  const common = range.commonAncestorContainer;
  const within = common instanceof Element ? common : common.parentElement;
  if (!within) return null;
  return {
    text: s.toString(),
    within,
    backward: s.anchorNode !== range.startContainer || s.anchorOffset !== range.startOffset,
    rects: () => [...range.getClientRects()].filter((r) => r.width > 0),
  };
}

function inField(el: Field, start: number, end: number): Selected {
  let measured: Box[] | undefined;
  let width = 0;
  return {
    text: el.value.slice(start, end),
    within: el,
    backward: el.selectionDirection === 'backward',
    rects() {
      // Measured again only when the field's width, and so its line breaks, changed.
      if (!measured || width !== el.clientWidth) {
        measured = measureField(el, start, end);
        width = el.clientWidth;
      }
      const at = el.getBoundingClientRect();
      const x = at.left + el.clientLeft - el.scrollLeft;
      const y = at.top + el.clientTop - el.scrollTop;
      return measured.map((r) => ({ left: r.left + x, top: r.top + y, right: r.right + x, bottom: r.bottom + y }));
    },
  };
}

/** The computed styles that decide where a field's characters go. */
const TEXT_STYLES = [
  'direction', 'font-family', 'font-size', 'font-stretch', 'font-style', 'font-variant', 'font-weight', 'letter-spacing',
  'line-height', 'overflow-wrap', 'padding-bottom', 'padding-left', 'padding-right', 'padding-top', 'tab-size', 'text-align',
  'text-indent', 'text-transform', 'word-break', 'word-spacing',
];

/**
 * The selected text's boxes relative to the field's scrolled content.
 * Browsers don't tell where a field's characters are, so a hidden copy with
 * the same text and styles is measured instead.
 */
function measureField(el: Field, start: number, end: number): Box[] {
  const copy = document.createElement('div');
  const style = getComputedStyle(el);
  for (const name of TEXT_STYLES) copy.style.setProperty(name, style.getPropertyValue(name));
  const lines = el instanceof HTMLTextAreaElement;
  // A password is as wide as its dots, and stays out of the page.
  const value = el.type === 'password' ? '•'.repeat(el.value.length) : el.value;
  Object.assign(copy.style, {
    position: 'fixed',
    left: '0',
    top: '0',
    visibility: 'hidden',
    boxSizing: 'border-box',
    width: `${el.clientWidth}px`,
    whiteSpace: lines ? 'pre-wrap' : 'pre',
  });
  const mark = document.createElement('span');
  mark.textContent = value.slice(start, end);
  // The trailing space keeps a last empty line.
  copy.append(value.slice(0, start), mark, `${value.slice(end)} `);
  document.body.append(copy);
  const boxes = [...mark.getClientRects()]
    .filter((r) => r.width > 0)
    // An input centres its one line, so the box is as tall as the input.
    .map((r) => ({ left: r.left, right: r.right, top: lines ? r.top : 0, bottom: lines ? r.bottom : el.clientHeight }));
  copy.remove();
  return boxes;
}

/** The part of the window where the content of `el` can show: inside every box that scrolls or cuts it. */
export function visibleArea(el: Element): Box {
  const area = { left: 0, top: 0, right: document.documentElement.clientWidth, bottom: window.innerHeight };
  const cut = (r: Box) => {
    area.left = Math.max(area.left, r.left);
    area.top = Math.max(area.top, r.top);
    area.right = Math.min(area.right, r.right);
    area.bottom = Math.min(area.bottom, r.bottom);
  };
  for (let at: Element | null = el; at && at !== document.body && at !== document.documentElement; at = at.parentElement) {
    const style = getComputedStyle(at);
    if (style.display !== 'inline' && (style.overflowX !== 'visible' || style.overflowY !== 'visible')) cut(at.getBoundingClientRect());
    // Nothing outside a dialog cuts it, and the app's bar is behind it.
    if (at instanceof HTMLDialogElement) return area;
  }
  // The app's bar stays on top of the page as it scrolls.
  const bar = document.querySelector('.topbar');
  if (bar && !bar.contains(el)) area.top = Math.max(area.top, bar.getBoundingClientRect().bottom);
  return area;
}
