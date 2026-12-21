<script lang="ts">
  import type { Snippet } from 'svelte';
  import { artifactUrl } from '../lib/api';
  import { clock } from '../lib/format';
  import { renderMarkdown } from '../lib/markdown';
  import { otherFiles, proofArtifactId } from '../lib/proof';
  import { proofLayout } from '../lib/proofTests';
  import type { Artifact, Proof } from '../lib/types';
  import ProofTestCard from './ProofTestCard.svelte';
  import ProofViewer, { type At } from './ProofViewer.svelte';
  import ScreenshotViewer from './ScreenshotViewer.svelte';

  // children render after the report (the ticket's Merge… bar, which pins
  // itself to the bottom of the screen while the report scrolls under it).
  // files: the stored records of the proof's files, which name them.
  let { proof, files, children }: { proof: Proof | null | undefined; files?: Artifact[]; children?: Snippet } = $props();
  // A report with the per-test layout shows one card per test; any other
  // (an older proof) is shown as it is.
  const layout = $derived(proofLayout(proof?.report));
  const html = $derived(layout ? '' : renderMarkdown(proof?.report));
  // Attached files the report doesn't show (an older proof's HTML report, a
  // log) are listed by name, never drawn as images.
  const others = $derived(proof ? otherFiles(proof.report, proof.files, files) : []);
  let opened = $state<At | null>(null);

  // ---- an older proof ----
  let body = $state<HTMLDivElement>();
  /** The screenshots of the report, in order, for the viewer. */
  let shots = $state<string[]>([]);
  let shotAt = $state<number | null>(null);

  function unavailable(): HTMLElement {
    const el = document.createElement('span');
    el.className = 'shot-missing';
    el.textContent = 'Screenshot unavailable';
    return el;
  }

  // The report's images become zoomable screenshots; one that points at no
  // stored artifact, or fails to load, becomes a placeholder.
  function inlineScreenshots(root: HTMLElement): void {
    const ids: string[] = [];
    for (const img of Array.from(root.querySelectorAll('img'))) {
      if (img.parentElement?.classList.contains('shot')) continue; // already inlined
      const id = proofArtifactId(img.getAttribute('src'));
      if (!id) {
        img.replaceWith(unavailable());
        continue;
      }
      const n = ids.push(id) - 1;
      const shot = document.createElement('button');
      shot.type = 'button';
      shot.className = 'shot';
      shot.setAttribute('aria-label', `Zoom ${img.alt || 'screenshot'}`);
      shot.onclick = () => (shotAt = n);
      img.replaceWith(shot);
      shot.append(img);
      img.onerror = () => shot.replaceWith(unavailable());
      img.src = artifactUrl(id);
    }
    shots = ids;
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
    {#if layout}
      {#if layout.head}
        <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
        <section class="panel md head small">{@html renderMarkdown(layout.head)}</section>
      {/if}
      <!-- Keyed by place: an older report can repeat a test's number. -->
      {#each layout.tests as t, i (i)}
        <ProofTestCard test={t} open={(k) => (opened = { test: i, k })} />
      {/each}
      {#if layout.tail}
        <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
        <section class="panel md small">{@html renderMarkdown(layout.tail)}</section>
      {/if}
    {:else}
      <section class="panel">
        {#key html}
          <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
          <div class="md report" bind:this={body}>{@html html}</div>
        {/key}
      </section>
    {/if}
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
  {#if layout}
    <ProofViewer tests={layout.tests} bind:open={opened} />
  {:else}
    <ScreenshotViewer items={shots.map((id) => ({ id }))} bind:index={shotAt} />
  {/if}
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
  .head :global(h1) {
    font-size: 1rem;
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
