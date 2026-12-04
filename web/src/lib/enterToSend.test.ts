import { describe, expect, it } from 'vitest';
import { sendsOnKey } from './enterToSend';

const key = (k: Partial<KeyboardEvent> = {}) => ({ key: 'Enter', shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, isComposing: false, keyCode: 13, ...k });

describe('sendsOnKey', () => {
  it('sends on plain Enter on desktop', () => {
    expect(sendsOnKey(key(), true)).toBe(true);
  });
  it('adds a new line on Shift+Enter on desktop', () => {
    expect(sendsOnKey(key({ shiftKey: true }), true)).toBe(false);
  });
  it('sends on Ctrl+Enter and Cmd+Enter, on desktop and touch', () => {
    for (const desktop of [true, false]) {
      expect(sendsOnKey(key({ ctrlKey: true }), desktop)).toBe(true);
      expect(sendsOnKey(key({ metaKey: true }), desktop)).toBe(true);
    }
  });
  it('adds a new line on plain Enter on a touch screen', () => {
    expect(sendsOnKey(key(), false)).toBe(false);
  });
  it('never sends while an input method is composing', () => {
    expect(sendsOnKey(key({ isComposing: true }), true)).toBe(false);
    expect(sendsOnKey(key({ isComposing: true, ctrlKey: true }), true)).toBe(false);
    expect(sendsOnKey(key({ keyCode: 229 }), true)).toBe(false);
  });
  it('ignores other keys', () => {
    expect(sendsOnKey(key({ key: 'a' }), true)).toBe(false);
  });
});
