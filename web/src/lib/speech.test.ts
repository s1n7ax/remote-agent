import { describe, expect, it } from 'vitest';
import { chunks, clean, Reader } from './speech';

interface FakeUtterance {
  text: string;
  onend: (() => void) | null;
  onerror: (() => void) | null;
}

function setup(supported = true) {
  const spoken: FakeUtterance[] = [];
  let cancels = 0;
  const changes: boolean[] = [];
  const synth = {
    speak: (u: SpeechSynthesisUtterance) => void spoken.push(u as unknown as FakeUtterance),
    cancel: () => void cancels++,
  };
  const utter = (text: string) => ({ text, onend: null, onerror: null }) as unknown as SpeechSynthesisUtterance;
  const reader = new Reader(supported ? synth : undefined, supported ? utter : undefined, (s) => changes.push(s));
  return { reader, spoken, changes, cancels: () => cancels };
}

describe('clean', () => {
  it('collapses whitespace and trims', () => {
    expect(clean('  Goal\n\n  On the   board\t app ')).toBe('Goal On the board app');
  });
});

describe('chunks', () => {
  it('keeps short text whole', () => {
    expect(chunks('Hello there. How are you?')).toEqual(['Hello there. How are you?']);
  });
  it('returns nothing for blank text', () => {
    expect(chunks(' \n\t ')).toEqual([]);
  });
  it('splits long text on sentence ends, losing no words', () => {
    const sentence = 'This is one sentence of a long paragraph that keeps going. ';
    const text = sentence.repeat(20);
    const out = chunks(text, 200);
    expect(out.length).toBeGreaterThan(1);
    for (const c of out) {
      expect(c.length).toBeLessThanOrEqual(200);
      expect(c.endsWith('going.')).toBe(true);
    }
    expect(out.join(' ')).toBe(clean(text));
  });
  it('splits a long sentence between words, and a long word inside it', () => {
    const words = Array.from({ length: 60 }, (_, i) => `word${i}`).join(' ');
    const out = chunks(words, 50);
    for (const c of out) expect(c.length).toBeLessThanOrEqual(50);
    expect(out.join(' ')).toBe(words);
    const long = 'x'.repeat(120);
    expect(chunks(`a ${long} b`, 50).join('').replace(/ /g, '')).toBe(`a${long}b`);
    for (const c of chunks(`a ${long} b`, 50)) expect(c.length).toBeLessThanOrEqual(50);
  });
});

describe('Reader', () => {
  it('reads the text as queued pieces and goes silent after the last one', () => {
    const { reader, spoken, changes } = setup();
    const text = 'One sentence that is long enough to matter here. '.repeat(10);
    expect(reader.read(text)).toBe('read');
    expect(spoken.length).toBeGreaterThan(1);
    expect(spoken.map((u) => u.text).join(' ')).toBe(clean(text));
    expect(reader.speaking).toBe(true);
    expect(spoken[0].onend).toBeNull(); // only the last piece ending ends the reading
    spoken.at(-1)!.onend!();
    expect(reader.speaking).toBe(false);
    expect(changes).toEqual([true, false]);
  });

  it('Alt+O with nothing selected does nothing when silent', () => {
    const { reader, spoken, changes } = setup();
    expect(reader.toggle('   ')).toBe('nothing');
    expect(spoken).toHaveLength(0);
    expect(changes).toEqual([]);
  });

  it('Alt+O stops the reading with nothing or the same text selected', () => {
    for (const again of ['', 'Hello  world']) {
      const { reader, cancels } = setup();
      expect(reader.toggle('Hello world')).toBe('read');
      expect(reader.toggle(again)).toBe('stopped');
      expect(reader.speaking).toBe(false);
      expect(cancels()).toBe(2);
    }
  });

  it('Alt+O with a different selection reads the new text instead', () => {
    const { reader, spoken, changes } = setup();
    reader.toggle('First text');
    const old = spoken[0];
    expect(reader.toggle('Second text')).toBe('read');
    expect(spoken.at(-1)!.text).toBe('Second text');
    old.onerror?.(); // the cancelled utterance reports late: it must not end the new reading
    expect(reader.speaking).toBe(true);
    expect(changes).toEqual([true]);
  });

  it('stop() silences it, and a speech error ends the reading', () => {
    const { reader, spoken } = setup();
    reader.read('Hello');
    reader.stop();
    expect(reader.speaking).toBe(false);
    reader.read('Again');
    spoken.at(-1)!.onerror!();
    expect(reader.speaking).toBe(false);
  });

  it('reports a browser without speech', () => {
    const { reader } = setup(false);
    expect(reader.supported).toBe(false);
    expect(reader.toggle('Hello')).toBe('unsupported');
    expect(reader.read('Hello')).toBe('unsupported');
    expect(reader.toggle('')).toBe('nothing');
  });
});
