<script lang="ts">
  // A text box that formats markdown as you type it (lib/liveMarkdown). The
  // editor loads on first use, so the board itself stays light; if it cannot
  // load, a plain text box takes its place.
  import { onMount } from 'svelte';
  import type { EditorView } from '@codemirror/view';

  let {
    value = $bindable(''),
    label,
    rows = 3,
    placeholder,
    oninput,
    onblur,
    onpaste,
  }: {
    value?: string;
    /** Names the text box for screen readers. */
    label: string;
    rows?: number;
    placeholder?: string;
    oninput?: () => void;
    onblur?: () => void;
    onpaste?: (e: ClipboardEvent) => void;
  } = $props();

  let host = $state<HTMLDivElement>();
  let view = $state.raw<EditorView>();
  let failed = $state(false);

  onMount(() => {
    let gone = false;
    let made: EditorView | undefined;
    import('../lib/liveMarkdown')
      .then(({ createMarkdownEditor }) => {
        if (gone || !host) return;
        made = createMarkdownEditor({
          parent: host,
          doc: value,
          label,
          placeholder,
          onchange: (text) => {
            if (text === value) return;
            value = text;
            oninput?.();
          },
          onblur: () => onblur?.(),
          onpaste: (e) => onpaste?.(e),
        });
        view = made;
      })
      .catch(() => {
        // An old tab after an app update can no longer fetch the editor.
        failed = true;
      });
    return () => {
      gone = true;
      made?.destroy();
    };
  });

  // Text changed from outside (cleared after Create) goes into the editor.
  $effect(() => {
    const text = value;
    if (view && text !== view.state.doc.toString()) {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
    }
  });
</script>

<div class="mdfield" style:--rows={rows}>
  {#if failed}
    <textarea bind:value {rows} {placeholder} aria-label={label} {oninput} {onblur} {onpaste}></textarea>
  {:else}
    {#if !view}<div class="loading" aria-hidden="true"></div>{/if}
    <div bind:this={host}></div>
  {/if}
</div>

<style>
  .mdfield {
    min-width: 0;
    color: var(--ink);
    font-weight: 400;
  }
  /* Holds the editor's place while it loads. */
  .loading {
    min-height: calc(var(--rows) * 1.45 * max(16px, 1rem) + 22px);
    border: 1px solid var(--line-strong);
    border-radius: var(--r-m);
    background: var(--raised);
  }
</style>
