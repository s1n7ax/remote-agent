<script lang="ts">
  import { renderMarkdown } from '../lib/markdown';

  /** `breaks`: a single line break stays a line break, for text typed in a plain box. */
  let { src, breaks = false }: { src: string | undefined; breaks?: boolean } = $props();
  const html = $derived(renderMarkdown(src, { breaks }));
</script>

<!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
<div class="md">{@html html}</div>
