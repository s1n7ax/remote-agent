# Markdown boxes edit the markdown itself, formatted in place

The boxes you type a ticket's Idea and your answers in are live markdown editors (CodeMirror): the text formats as you type, and the markdown symbols hide except on the line you are editing, but the document is always the markdown you typed, saved exactly as typed. The user chose this over a word-processor editor, and over a Write / Preview switch, which they found too far from the formatting.

## Considered Options

- **A word-processor editor (TipTap, Milkdown).** The symbols disappear for good, but the editor rebuilds the markdown when it saves, so the saved text can differ from what you typed (`*` becoming `_`, list markers and spacing rewritten).
- **Symbols always visible, only styled.** The simplest editor and nothing moves while you type, but it looks less finished.

## Consequences

The editor loads on first use, so the board's own script stays the same size, and a plain text box takes its place if the editor cannot load. Enter, paste and the keyboard never add markdown for you: no list continuation, no link-on-paste.
