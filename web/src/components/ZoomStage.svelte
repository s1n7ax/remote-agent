<script lang="ts" module>
  /** Where the view is, independent of the image's size: zoom, and the image point at the centre (0..1). */
  export interface Rel {
    scale: number;
    cx: number;
    cy: number;
  }
</script>

<script lang="ts">
  // One image that fits the stage and can be zoomed (pinch, double tap, wheel)
  // and moved while zoomed (drag). A swipe while not zoomed is handed up.
  let {
    src,
    alt,
    initial = null,
    onswipe,
    ontap,
    onview,
  }: {
    src: string;
    alt: string;
    /** Applied each time a new image loads (keeps the zoom across Before/After). */
    initial?: Rel | null;
    onswipe?: (dir: 1 | -1) => void;
    ontap?: () => void;
    /** Called when the user zooms or moves this image (not when set() moves it). */
    onview?: (r: Rel) => void;
  } = $props();

  const MAX = 8;
  let stage = $state<HTMLDivElement>();
  let W = $state(0);
  let H = $state(0);
  let nw = $state(0);
  let nh = $state(0);
  let s = $state(1);
  let tx = $state(0);
  let ty = $state(0);
  let swipeDx = $state(0);
  let animate = $state(false);

  const fit = $derived(nw && W ? Math.min(W / nw, H / nh) : 0);
  const w0 = $derived(nw * fit);
  const h0 = $derived(nh * fit);
  const zoomed = $derived(s > 1.01);

  function clamp(): void {
    const w = w0 * s;
    const h = h0 * s;
    tx = w <= W ? (W - w) / 2 : Math.min(0, Math.max(W - w, tx));
    ty = h <= H ? (H - h) / 2 : Math.min(0, Math.max(H - h, ty));
  }

  /** Zooms to `next` keeping the image point under (px, py) where it is. */
  function zoomAt(next: number, px: number, py: number): void {
    next = Math.min(MAX, Math.max(1, next));
    tx = px - ((px - tx) * next) / s;
    ty = py - ((py - ty) * next) / s;
    s = next;
    clamp();
  }

  function reset(): void {
    s = 1;
    clamp();
  }

  function rel(): Rel {
    return { scale: s, cx: (W / 2 - tx) / (w0 * s), cy: (H / 2 - ty) / (h0 * s) };
  }

  /** Moves the view to `r` (another image's view, for zooming two images together). */
  export function set(r: Rel): void {
    if (w0) apply(r);
  }

  function emit(): void {
    if (onview && w0) onview(rel());
  }

  function apply(r: Rel | null): void {
    s = r ? Math.min(MAX, Math.max(1, r.scale)) : 1;
    if (r) {
      tx = W / 2 - r.cx * w0 * s;
      ty = H / 2 - r.cy * h0 * s;
    }
    clamp();
  }

  function onload(e: Event): void {
    const img = e.currentTarget as HTMLImageElement;
    nw = img.naturalWidth || 1;
    nh = img.naturalHeight || 1;
    queueMicrotask(() => apply(initial));
  }

  // Keep the same spot of the image in view when the stage resizes (rotation,
  // a window resize, the other half of the proof viewer closing).
  $effect(() => {
    if (!stage) return;
    const ro = new ResizeObserver(() => {
      const r = w0 ? rel() : null;
      W = stage!.clientWidth;
      H = stage!.clientHeight;
      apply(r);
    });
    ro.observe(stage);
    return () => ro.disconnect();
  });

  // ---- gestures ----
  const pts = new Map<number, { x: number; y: number }>();
  let start: { x: number; y: number; t: number; tx: number; ty: number } | null = null;
  let pinch: { d: number; s: number; mx: number; my: number; tx: number; ty: number } | null = null;
  let moved = false;
  let lastTap = { t: 0, x: 0, y: 0 };
  let tapTimer: ReturnType<typeof setTimeout> | undefined;
  $effect(() => () => clearTimeout(tapTimer));

  function local(e: PointerEvent | WheelEvent | MouseEvent) {
    const r = stage!.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  function pinchState() {
    const [a, b] = [...pts.values()];
    return { d: Math.hypot(a.x - b.x, a.y - b.y) || 1, mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2 };
  }

  function onpointerdown(e: PointerEvent): void {
    stage!.setPointerCapture(e.pointerId);
    animate = false;
    pts.set(e.pointerId, local(e));
    if (pts.size === 1) {
      const p = local(e);
      start = { x: p.x, y: p.y, t: Date.now(), tx, ty };
      moved = false;
    } else if (pts.size === 2) {
      const p = pinchState();
      pinch = { d: p.d, s, mx: p.mx, my: p.my, tx, ty };
      swipeDx = 0;
      moved = true;
    }
  }

  function onpointermove(e: PointerEvent): void {
    if (!pts.has(e.pointerId)) return;
    pts.set(e.pointerId, local(e));
    if (pinch && pts.size >= 2) {
      const p = pinchState();
      const next = Math.min(MAX, Math.max(1, (pinch.s * p.d) / pinch.d));
      // The image point under the start midpoint follows the moving midpoint.
      tx = p.mx - ((pinch.mx - pinch.tx) * next) / pinch.s;
      ty = p.my - ((pinch.my - pinch.ty) * next) / pinch.s;
      s = next;
      clamp();
      emit();
      return;
    }
    if (!start || pts.size !== 1) return;
    const p = local(e);
    const dx = p.x - start.x;
    const dy = p.y - start.y;
    if (Math.hypot(dx, dy) > 8) moved = true;
    if (zoomed) {
      tx = start.tx + dx;
      ty = start.ty + dy;
      clamp();
      emit();
    } else if (onswipe) {
      swipeDx = dx;
    }
  }

  function onpointerup(e: PointerEvent): void {
    if (!pts.delete(e.pointerId)) return;
    if (pts.size === 1 && pinch) {
      // Back to one finger after a pinch: pan from here.
      pinch = null;
      const [p] = [...pts.values()];
      start = { x: p.x, y: p.y, t: Date.now(), tx, ty };
      return;
    }
    if (pts.size) return;
    pinch = null;
    const p = local(e);
    if (start && !moved && Date.now() - start.t < 300) tap(p.x, p.y);
    else if (!zoomed && Math.abs(swipeDx) > 60 && onswipe) onswipe(swipeDx < 0 ? 1 : -1);
    animate = true;
    swipeDx = 0;
    start = null;
  }

  function tap(x: number, y: number): void {
    const now = Date.now();
    if (now - lastTap.t < 300 && Math.hypot(x - lastTap.x, y - lastTap.y) < 30) {
      clearTimeout(tapTimer);
      lastTap.t = 0;
      animate = true;
      if (zoomed) reset();
      else zoomAt(2.5, x, y);
      emit();
      return;
    }
    lastTap = { t: now, x, y };
    clearTimeout(tapTimer);
    tapTimer = setTimeout(() => ontap?.(), 300);
  }

  function onwheel(e: WheelEvent): void {
    e.preventDefault();
    animate = false;
    const p = local(e);
    zoomAt(s * Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.002)), p.x, p.y);
    emit();
  }
</script>

<div
  class="stage"
  bind:this={stage}
  class:zoomed
  role="presentation"
  {onpointerdown}
  {onpointermove}
  {onpointerup}
  onpointercancel={onpointerup}
  {onwheel}
>
  {#key src}
    <img
      {src}
      {alt}
      draggable="false"
      {onload}
      class:animate
      style:width="{w0}px"
      style:height="{h0}px"
      style:transform="translate({tx + swipeDx}px, {ty}px) scale({s})"
    />
  {/key}
</div>

<style>
  .stage {
    position: relative;
    width: 100%;
    height: 100%;
    overflow: hidden;
    touch-action: none;
    cursor: zoom-in;
    user-select: none;
    -webkit-user-select: none;
  }
  .stage.zoomed {
    cursor: grab;
  }
  img {
    position: absolute;
    left: 0;
    top: 0;
    transform-origin: 0 0;
    max-width: none;
    -webkit-user-drag: none;
  }
  img.animate {
    transition: transform 0.18s ease-out;
  }
</style>
