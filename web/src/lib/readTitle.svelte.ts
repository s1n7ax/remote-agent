// The Proof tab's Read buttons: each reads one test title aloud.
import { app } from './app.svelte';
import { Reader } from './speech';

/** The title being read, or null when silent. */
export const reading = $state<{ text: string | null }>({ text: null });

const reader = new Reader(
  typeof speechSynthesis !== 'undefined' ? speechSynthesis : undefined,
  typeof SpeechSynthesisUtterance !== 'undefined' ? (t) => new SpeechSynthesisUtterance(t) : undefined,
  (speaking) => {
    if (!speaking) reading.text = null;
  },
);

/** Reads `title`, or stops it when it is the one being read. */
export function toggleTitle(title: string): void {
  if (reading.text === title) {
    reader.stop();
    return;
  }
  const o = reader.read(title);
  if (o === 'unsupported') app.notify("This browser can't read aloud", 'error');
  else if (o === 'read') reading.text = title;
}
