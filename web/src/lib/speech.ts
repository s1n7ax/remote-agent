// Read-aloud: speaks text with the browser's built-in speech (Web Speech API),
// at the device's default voice and rate. Nothing goes to a server.

/** The parts of `window.speechSynthesis` the reader uses. */
export interface Synth {
  speak(u: SpeechSynthesisUtterance): void;
  cancel(): void;
}

/** Longest piece spoken as one utterance: Chrome stops long utterances after about 15 s. */
const MAX_CHUNK = 200;

/** Collapses runs of whitespace, so line breaks and indentation are not read as pauses or symbols. */
export function clean(text: string): string {
  return text.replace(/\s+/g, ' ').trim();
}

/**
 * Splits text into pieces of at most `max` characters, breaking after
 * sentence ends where it can, then between words, and only inside a word
 * that is longer than `max` on its own.
 */
export function chunks(text: string, max = MAX_CHUNK): string[] {
  const sentences = clean(text).split(/(?<=[.!?;:] )/);
  const out: string[] = [];
  let cur = '';
  const push = () => {
    if (cur.trim()) out.push(cur.trim());
    cur = '';
  };
  for (const s of sentences) {
    if ((cur + s).trim().length <= max) {
      cur += s;
      continue;
    }
    push();
    for (const w of s.split(/(?<=\s)/)) {
      if ((cur + w).trim().length <= max) {
        cur += w;
        continue;
      }
      push();
      let word = w;
      while (word.trim().length > max) {
        out.push(word.slice(0, max));
        word = word.slice(max);
      }
      cur = word;
    }
  }
  push();
  return out;
}

/** What a press of Alt+O (or a tap on the control) did. */
export type Outcome = 'read' | 'stopped' | 'nothing' | 'unsupported';

/** Speaks one text at a time; reading a new text replaces the current one. */
export class Reader {
  /** The text being read, or null when silent. */
  #current: string | null = null;
  /** Bumped on every start and stop, so a cancelled utterance's late events are ignored. */
  #gen = 0;

  constructor(
    private readonly synth: Synth | undefined,
    private readonly utter: ((text: string) => SpeechSynthesisUtterance) | undefined,
    private readonly onChange: (speaking: boolean) => void,
  ) {}

  get supported(): boolean {
    return !!this.synth && !!this.utter;
  }

  get speaking(): boolean {
    return this.#current !== null;
  }

  /** Reads `text` from the start, replacing whatever is being read. */
  read(text: string): Outcome {
    const pieces = chunks(text);
    if (!pieces.length) return 'nothing';
    if (!this.synth || !this.utter) return 'unsupported';
    this.synth.cancel();
    const gen = ++this.#gen;
    this.#set(clean(text));
    const done = () => {
      if (gen === this.#gen) this.#set(null);
    };
    pieces.forEach((p, i) => {
      const u = this.utter!(p);
      u.onerror = done;
      if (i === pieces.length - 1) u.onend = done;
      this.synth!.speak(u);
    });
    return 'read';
  }

  stop(): void {
    this.#gen++;
    this.synth?.cancel();
    this.#set(null);
  }

  /**
   * Alt+O: with nothing new selected it stops the reading (or does nothing
   * when silent); with a different selection it reads that instead.
   */
  toggle(selection: string): Outcome {
    const text = clean(selection);
    if (this.speaking && (!text || text === this.#current)) {
      this.stop();
      return 'stopped';
    }
    return text ? this.read(text) : 'nothing';
  }

  #set(text: string | null): void {
    const was = this.speaking;
    this.#current = text;
    if (was !== this.speaking) this.onChange(this.speaking);
  }
}
