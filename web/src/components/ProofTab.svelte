<script lang="ts">
  import type { Snippet } from 'svelte';
  import { artifactUrl } from '../lib/api';
  import { clock } from '../lib/format';
  import { renderMarkdown } from '../lib/markdown';
  import { otherFiles, proofArtifactId } from '../lib/proof';
  import { proofLayout, proofShots } from '../lib/proofTests';
  import type { Artifact, Proof } from '../lib/types';
  import ProofTestCard from './ProofTestCard.svelte';
  import ProofViewer from './ProofViewer.svelte';
  import ScreenshotViewer from './ScreenshotViewer.svelte';

  let { proof, files, children }: { proof: Proof | null | undefined; files?: Artifact[]; children?: Snippet } = $props();
  const html = $derived(renderMarkdown(proof?.report));
  const layout = $derived(proofLayout(html));
  // The summary table repeats what every test card shows, so it goes.
  const head = $derived(layout ? layout.head.replace(/<table>(?:(?!<\/table>)[\s\S])*?<th>#<\/th>[\s\S]*?<\/table>/, '') : '');
  const shots = $derived(layout ? proofShots(layout.tests) : []);
  const others = $derived(proof ? otherFiles(proof.report, proof.files, files) : []);
  let shotAt = $state<number | null>(null);

  // ---- older proofs: shown as they are, screenshots open in the viewer ----
  let body = $state<HTMLDivElement>();
  let oldIds = $state<string[]>([]);
  let oldAt = $state<number | null>(null);
  function unavailable(): HTMLElement {
    const el = document.createElement('span');
    el.className = 'shot-missing';
    el.textContent = 'Screenshot unavailable';
    return el;
  }
  function inlineScreenshots(root: HTMLElement): void {
    const ids: string[] = [];
    for (const img of Array.from(root.querySelectorAll('img'))) {
      if (img.parentElement?.classList.contains('shot')) continue;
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
      shot.onclick = () => (oldAt = n);
      img.replaceWith(shot);
      shot.append(img);
      img.onerror = () => shot.replaceWith(unavailable());
      img.src = artifactUrl(id);
    }
    oldIds = ids;
  }
  $effect(() => {
    if (body) inlineScreenshots(body);
  });

  function open(id: string): void {
    shotAt = shots.findIndex((s) => s.id === id);
  }
</script>

{#if !proof}
  <div class="empty"><p>No proof yet.</p><p class="small">The verify stage attaches its report and screenshots here.</p></div>
{:else}
  <div class="proof">
    <div class={['verdict', { pass: proof.verdict === 'PASS' }]}>
      <span class="v">{proof.verdict === 'PASS' ? 'Passed' : proof.verdict === 'FAIL' ? 'Failed' : proof.verdict}</span>
      <span class="small">Verified {clock(proof.createdAt)}</span>
    </div>
    {@render children?.()}
    {#if layout}
      {#if head.trim()}
        <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
        <section class="panel md head small">{@html head}</section>
      {/if}
      {#each layout.tests as t (t.n)}
        <ProofTestCard test={t} {open} />
      {/each}
      {#if layout.tail.trim()}
        <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
        <section class="panel md small">{@html layout.tail}</section>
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
                <a href={artifactUrl(f.id)} target="_blank" rel="noopener noreferrer">{f.name}</a>
              {:else}
                <span class="muted">{f.id} (unavailable)</span>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  </div>
  <ProofViewer {shots} bind:index={shotAt} />
  <ScreenshotViewer items={oldIds.map((id) => ({ id }))} bind:index={oldAt} />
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
  .report :global(.shot-missing) {
    display: flex;
    align-items: center;
    justify-content: center;
    width: min(100%, 320px);
    min-height: 80px;
    border: 1px dashed var(--line);
    border-radius: var(--r-m);
    color: var(--muted);
    font-size: 0.85rem;
  }
</style>
