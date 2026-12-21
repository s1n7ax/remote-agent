<script lang="ts">
  import type { Snippet } from 'svelte';
  import { artifactUrl } from '../lib/api';
  import { clock } from '../lib/format';
  import { renderMarkdown } from '../lib/markdown';
  import { otherFiles, proofArtifactId } from '../lib/proof';
  import type { Artifact, Proof } from '../lib/types';
  import ImageZoom from './ImageZoom.svelte';

  // children render after the report (the ticket's Merge… bar, which pins
  // itself to the bottom of the screen while the report scrolls under it).
  // files: the stored records of the proof's files, which name them.
  let { proof, files, children }: { proof: Proof | null | undefined; files?: Artifact[]; children?: Snippet } = $props();
  const html = $derived(renderMarkdown(proof?.report));
  // Attached files the report doesn't show (an older proof's HTML report, a
  // log) are listed by name, never drawn as images.
  const others = $derived(proof ? otherFiles(proof.report, proof.files, files) : []);
  let body = $state<HTMLDivElement>();
  let zoomed = $state<string | null>(null);

  function unavailable(): HTMLElement {
    const el = document.createElement('span');
    el.className = 'shot-missing';
    el.textContent = 'Screenshot unavailable';
    return el;
  }

  // The report's images become zoomable screenshots; one that points at no
  // stored artifact, or fails to load, becomes a placeholder.
  function inlineScreenshots(root: HTMLElement): void {
    for (const img of Array.from(root.querySelectorAll('img'))) {
      if (img.parentElement?.classList.contains('shot')) continue; // already inlined
      const id = proofArtifactId(img.getAttribute('src'));
      if (!id) {
        img.replaceWith(unavailable());
        continue;
      }
      const shot = document.createElement('button');
      shot.type = 'button';
      shot.className = 'shot';
      shot.setAttribute('aria-label', `Zoom ${img.alt || 'screenshot'}`);
      shot.onclick = () => (zoomed = id);
      img.replaceWith(shot);
      shot.append(img);
      img.onerror = () => shot.replaceWith(unavailable());
      img.src = artifactUrl(id);
    }
  }

  // {#key html} gives each report a fresh element, so body changes with it.
  $effect(() => {
    if (body) inlineScreenshots(body);
  });
</script>

{#if !proof}
  <div class="empty"><p>No proof yet.</p><p class="small">The verify stage attaches its report and screenshots here.</p></div>
{:else}
  <div class="proof">
    <div class={['verdict', { pass: proof.verdict === 'PASS' }]}>
      <span class="v">{proof.verdict === 'PASS' ? 'Passed' : proof.verdict === 'FAIL' ? 'Failed' : proof.verdict}</span>
      <span class="small">Verified {clock(proof.createdAt)}</span>
    </div>
    <section class="panel">
      {#key html}
        <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
        <div class="md report" bind:this={body}>{@html html}</div>
      {/key}
    </section>
    {#if others.length}
      <section class="panel">
        <h3>Other files</h3>
        <ul class="files">
          {#each others as f (f.id)}
            <li>
              {#if f.name}
                <!-- The artifact endpoint serves HTML and SVG as plain text. -->
                <a href={artifactUrl(f.id)} target="_blank" rel="noopener noreferrer">{f.name}</a>
              {:else}
                <span class="muted">{f.id} (unavailable)</span>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}
    {@render children?.()}
  </div>
  <ImageZoom src={zoomed && artifactUrl(zoomed)} alt="Screenshot enlarged" onclose={() => (zoomed = null)} />
{/if}

<style>
  .proof {
    display: grid;
    gap: 12px;
  }
  .verdict {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    padding: 14px 16px;
    border-radius: var(--r-l);
    background: var(--bad-soft);
    color: var(--bad);
  }
  .verdict.pass {
    background: var(--ok-soft);
    color: var(--ok);
  }
  .v {
    font-size: 1.15rem;
    font-weight: 600;
  }
  .files {
    margin: 0;
    padding-left: 20px;
    overflow-wrap: anywhere;
  }
  /* Markdown tables are display: block (for horizontal scroll), which turns
     table-layout off; a screenshot table is a real table so its columns stay equal. */
  .report :global(table:has(.shot, .shot-missing)) {
    display: table;
    table-layout: fixed;
    width: 100%;
  }
  .report :global(.shot) {
    display: block;
    padding: 0;
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    overflow: hidden;
    background: var(--sunken);
    cursor: zoom-in;
    width: min(100%, 320px);
  }
  .report :global(.shot img) {
    display: block;
    width: 100%;
    height: auto;
  }
  /* A before/after pair lines up at the top of its row. */
  .report :global(td:has(.shot, .shot-missing)) {
    vertical-align: top;
  }
  /* Wide screens: a screenshot takes the width it has, up to its own size, and
     never grows taller than the window. */
  @media (min-width: 900px) {
    .report :global(.shot) {
      width: fit-content;
      max-width: 100%;
    }
    .report :global(.shot img) {
      width: auto;
      max-width: 100%;
      max-height: calc(100vh - var(--topbar-h) - 96px);
    }
    .report :global(.shot + .shot) {
      margin-top: 8px;
    }
  }
  .report :global(.shot-missing) {
    display: flex;
    align-items: center;
    justify-content: center;
    width: min(100%, 320px);
    min-height: 80px;
    padding: 8px 12px;
    border: 1px dashed var(--line);
    border-radius: var(--r-m);
    background: var(--sunken);
    color: var(--muted);
    font-size: 0.85rem;
    text-align: center;
  }
</style>
