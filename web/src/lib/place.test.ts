import { describe, expect, it } from 'vitest';
import { clampSpot, placeBeside, visibleBox } from './place';

const view = { width: 1280, height: 800 };
const size = { width: 160, height: 44 };
const text = { left: 300, top: 400, right: 700, bottom: 424 };

describe('placeBeside', () => {
  it('goes just below the text after selecting downwards, centred on the cursor', () => {
    expect(placeBeside(text, 500, false, size, view)).toEqual({ left: 420, top: 432 });
  });

  it('goes just above the text after selecting upwards', () => {
    expect(placeBeside(text, 500, true, size, view)).toEqual({ left: 420, top: 348 });
  });

  it('takes the other side when the wanted one has no room', () => {
    expect(placeBeside({ ...text, top: 760, bottom: 784 }, 500, false, size, view).top).toBe(708);
    expect(placeBeside({ ...text, top: 10, bottom: 34 }, 500, true, size, view).top).toBe(42);
  });

  it('stays inside the window when neither side has room', () => {
    const tall = { ...text, top: 0, bottom: 800 };
    expect(placeBeside(tall, 500, false, size, view).top).toBe(748);
    expect(placeBeside(tall, 500, true, size, view).top).toBe(8);
  });

  it('stays inside the window at the left and right edges', () => {
    expect(placeBeside(text, 2, false, size, view).left).toBe(8);
    expect(placeBeside(text, 1279, false, size, view).left).toBe(1112);
  });
});

describe('clampSpot', () => {
  it('leaves a spot inside the window alone', () => {
    expect(clampSpot({ left: 420, top: 432 }, size, view)).toEqual({ left: 420, top: 432 });
  });

  it('keeps the left and top edges in a window smaller than the control', () => {
    expect(clampSpot({ left: 420, top: 432 }, size, { width: 100, height: 30 })).toEqual({ left: 8, top: 8 });
  });
});

describe('visibleBox', () => {
  const area = { left: 0, top: 52, right: 1280, bottom: 800 };

  it('joins the visible parts of every line', () => {
    const lines = [
      { left: 300, top: 40, right: 500, bottom: 64 },
      { left: 100, top: 64, right: 400, bottom: 88 },
    ];
    expect(visibleBox(lines, area)).toEqual({ left: 100, top: 52, right: 500, bottom: 88 });
  });

  it('is null when all of the text is scrolled out', () => {
    expect(visibleBox([{ left: 300, top: 20, right: 500, bottom: 52 }], area)).toBeNull();
    expect(visibleBox([], area)).toBeNull();
  });

  it('leaves out what is under a pinned bar', () => {
    const tabs = { left: 0, top: 52, right: 1280, bottom: 97 };
    const foot = { left: 0, top: 740, right: 1280, bottom: 800 };
    const line = (top: number) => [{ left: 300, top, right: 500, bottom: top + 20 }];
    expect(visibleBox(line(64), area, [tabs, foot])).toBeNull();
    expect(visibleBox(line(760), area, [tabs, foot])).toBeNull();
    expect(visibleBox(line(90), area, [tabs, foot])).toEqual({ left: 300, top: 97, right: 500, bottom: 110 });
    expect(visibleBox(line(730), area, [tabs, foot])).toEqual({ left: 300, top: 730, right: 500, bottom: 740 });
  });

  it('keeps text beside or above a bar that has not reached the top yet', () => {
    const bar = { left: 0, top: 300, right: 400, bottom: 345 };
    const above = { left: 100, top: 200, right: 300, bottom: 220 };
    const beside = { left: 500, top: 310, right: 600, bottom: 330 };
    expect(visibleBox([above], area, [bar])).toEqual(above);
    expect(visibleBox([beside], area, [bar])).toEqual(beside);
  });
});
