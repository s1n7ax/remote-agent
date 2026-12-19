<script lang="ts">
  // A text box that takes markdown, with a Write / Preview switch. Write is the
  // plain text box; Preview shows the text as it will be shown once saved.
  // Switching never changes the text.
  import Markdown from './Markdown.svelte';
  import Segments from './Segments.svelte';

  let {
    value = $bindable(''),
    label,
    rows = 3,
    placeholder,
    preview = (s: string) => s,
    oninput,
    onblur,
    onpaste,
  }: {
    value?: string;
    /** Names the text box and the switch for screen readers. */
    label: string;
    rows?: number;
    placeholder?: string;
    /** Turns the text into the markdown to preview, e.g. to link ticket mentions. */
    preview?: (s: string) => string;
    oninput?: () => void;
    onblur?: () => void;
    onpaste?: (e: ClipboardEvent) => void;
  } = $props();

  let mode = $state<'write' | 'preview'>('write');
</script>

<div class="mdfield">
  <div class="switch">
    <Segments
      label="{label}: write or preview"
      options={[
        { value: 'write', label: 'Write' },
        { value: 'preview', label: 'Preview' },
      ]}
      value={mode}
      onchange={(m) => (mode = m)} />
  </div>
  {#if mode === 'write'}
    <textarea bind:value {rows} {placeholder} aria-label={label} {oninput} {onblur} {onpaste}></textarea>
  {:else}
    <div class="preview" aria-label="{label} preview" role="region">
      {#if value.trim()}<Markdown src={preview(value)} breaks />{:else}<p class="muted">Nothing to preview.</p>{/if}
    </div>
  {/if}
</div>

<style>
  .mdfield {
    display: grid;
    gap: 6px;
    min-width: 0;
  }
  .switch {
    justify-self: start;
    width: 200px;
    max-width: 100%;
  }
  .preview {
    min-height: 96px;
    padding: 10px 12px;
    border: 1px dashed var(--line-strong);
    border-radius: var(--r-m);
    background: var(--surface);
    color: var(--ink);
    font-size: 0.95rem;
    font-weight: 400;
    line-height: 1.45;
    min-width: 0;
  }
  .preview p.muted {
    margin: 0;
  }
</style>
