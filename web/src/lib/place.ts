// Where the Read aloud control goes on a computer: just past the end of the
// selected text, inside the window. Pure arithmetic, in window coordinates.

export interface Box {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

export interface Size {
  width: number;
  height: number;
}

export interface Spot {
  left: number;
  top: number;
}

/** Space between the text and the control, and between the control and the window's edges. */
const GAP = 8;

/** The box around the parts of `rects` inside `area`, or null when none of them shows. */
export function visibleBox(rects: Box[], area: Box): Box | null {
  let out: Box | null = null;
  for (const r of rects) {
    const left = Math.max(r.left, area.left);
    const top = Math.max(r.top, area.top);
    const right = Math.min(r.right, area.right);
    const bottom = Math.min(r.bottom, area.bottom);
    if (right <= left || bottom <= top) continue;
    out = out
      ? { left: Math.min(out.left, left), top: Math.min(out.top, top), right: Math.max(out.right, right), bottom: Math.max(out.bottom, bottom) }
      : { left, top, right, bottom };
  }
  return out;
}

/** Moves a spot the least it takes for the whole control to be inside the window. */
export function clampSpot(spot: Spot, size: Size, view: Size): Spot {
  const clamp = (at: number, length: number, room: number) => Math.max(GAP, Math.min(at, room - length - GAP));
  return { left: clamp(spot.left, size.width, view.width), top: clamp(spot.top, size.height, view.height) };
}

/**
 * The control's top left corner: centred on `x`, below the text or above it.
 * It takes the other side when the wanted one has no room, and covers the
 * text only when neither has.
 */
export function placeBeside(text: Box, x: number, above: boolean, size: Size, view: Size): Spot {
  const over = text.top - GAP - size.height;
  const under = text.bottom + GAP;
  const overFits = over >= GAP;
  const underFits = under + size.height <= view.height - GAP;
  const top = above ? (overFits || !underFits ? over : under) : underFits || !overFits ? under : over;
  return clampSpot({ left: x - size.width / 2, top }, size, view);
}
