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
  const out: string[] = [];
  let cur = '';
  /** Appends `piece` to the current chunk when it still fits. */
  const add = (piece: string): boolean => {
    const next = cur ? `${cur} ${piece}` : piece;
    if (next.length > max) return false;
    cur = next;
    return true;
  };
  const flush = () => {
    if (cur) out.push(cur);
    cur = '';
  };
  // clean() leaves no newlines, so "\n" safely marks the sentence ends.
  for (const sentence of clean(text).replace(/([.!?;:]) /g, '$1\n').split('\n')) {
    if (add(sentence)) continue;
    flush();
    if (add(sentence)) continue;
    for (let word of sentence.split(' ')) {
      if (add(word)) continue;
      flush();
      while (word.length > max) {
        out.push(word.slice(0, max));
        word = word.slice(max);
      }
      cur = word;
    }
  }
  flush();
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

  get speaking(): boolean {
    return this.#current !== null;
  }

  /** Reads `text` from the start, replacing whatever is being read. */
  read(text: string): Outcome {
    const pieces = chunks(text);
    if (!pieces.length) return 'nothing';
    const { synth, utter } = this;
    if (!synth || !utter) return 'unsupported';
    synth.cancel();
    const gen = ++this.#gen;
    this.#set(clean(text));
    const done = () => {
      if (gen === this.#gen) this.#set(null);
    };
    pieces.forEach((p, i) => {
      const u = utter(p);
      u.onerror = done;
      if (i === pieces.length - 1) u.onend = done;
      synth.speak(u);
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
