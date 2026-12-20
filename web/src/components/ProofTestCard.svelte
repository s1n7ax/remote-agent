<script lang="ts">
  import { artifactUrl } from '../lib/api';
  import type { ProofTest } from '../lib/proofTests';
  import { reading, toggleTitle } from '../lib/readTitle.svelte';
  import Icon from './Icon.svelte';

  // Prototype C — split: Before stacked above After, each at full width.
  let { test, open }: { test: ProofTest; open: (id: string) => void } = $props();
  let showSteps = $state(false);
  const sides = $derived([
    ...(test.before ? [{ name: 'Before', side: test.before }] : []),
    { name: 'After', side: test.after },
  ]);
  const any = $derived(sides.some((x) => x.side.ids.length || x.side.missing));
  const vclass = $derived(test.verdict === 'PASS' ? 'pass' : test.verdict === 'FAIL' ? 'fail' : 'notrun');
</script>

<section class="card panel">
  <div class="head">
    <button class="title" type="button" aria-expanded={showSteps} onclick={() => (showSteps = !showSteps)}>
      <span class={['chip', vclass]}>{test.verdict === 'NOT RUN' ? 'Not run' : test.verdict === 'PASS' ? 'Pass' : 'Fail'}</span>
      <span class="t">{test.title}</span>
    </button>
    <button class={['read', { on: reading.text === test.title }]} type="button" aria-label={reading.text === test.title ? 'Stop reading' : `Read “${test.title}”`} onclick={() => toggleTitle(test.title)}>
      <Icon name={reading.text === test.title ? 'stop' : 'speaker'} size={18} />
    </button>
  </div>

  {#if test.why}
    <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
    <p class={['why', vclass]}>{@html test.why}</p>
  {/if}

  {#if any}
    <div class="pair">
      {#each sides as x (x.name)}
        <div class="side">
          <div class={['lbl', x.name.toLowerCase()]}>{x.name}</div>
          {#each x.side.ids as id (id)}
            <button type="button" class="shot" onclick={() => open(id)} aria-label="Open {x.name} screenshot full screen">
              <img src={artifactUrl(id)} alt="{x.name} screenshot" loading="lazy" />
            </button>
          {/each}
          {#each { length: x.side.missing } as _, i (i)}<span class="shot-missing">Screenshot unavailable</span>{/each}
          {#if !x.side.ids.length && !x.side.missing}<p class="muted small none">No screenshot.</p>{/if}
          <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
          {#if x.side.note}<p class="note small">{@html x.side.note}</p>{/if}
        </div>
      {/each}
    </div>
  {:else}
    <p class="muted small none">No screenshot.</p>
  {/if}
  <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
  {#if test.other}<div class="md small">{@html test.other}</div>{/if}

  {#if test.steps || test.dumps}
    <button class="toggle small" type="button" aria-expanded={showSteps} onclick={() => (showSteps = !showSteps)}>
      <span class={['chev', { open: showSteps }]}><Icon name="chevron" size={16} /></span>
      {showSteps ? 'Hide steps' : 'Steps'}
    </button>
    {#if showSteps}
      <!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized by DOMPurify -->
      <div class="md steps">{@html test.steps}{@html test.dumps}</div>
    {/if}
  {/if}
</section>

<style>
  .card {
    display: grid;
    gap: 10px;
  }
  .head {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }
  .title {
    flex: 1;
    display: flex;
    align-items: baseline;
    gap: 8px;
    padding: 4px 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .t {
    font-weight: 600;
    line-height: 1.35;
  }
  .chip {
    flex: none;
    padding: 1px 8px;
    border-radius: 999px;
    font-size: 0.75rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }
  .chip.pass {
    background: var(--ok-soft);
    color: var(--ok);
  }
  .chip.fail {
    background: var(--bad-soft);
    color: var(--bad);
  }
  .chip.notrun {
    background: var(--pending-soft);
    color: var(--pending);
  }
  .read {
    flex: none;
    width: 40px;
    height: 40px;
    border: 1px solid var(--line);
    border-radius: 20px;
    background: var(--raised);
    color: var(--ink-2);
    display: grid;
    place-items: center;
    cursor: pointer;
  }
  .read.on {
    background: var(--ink);
    color: var(--bg);
    border-color: var(--ink);
  }
  .why {
    margin: 0;
    padding: 8px 12px;
    border-radius: var(--r-m);
  }
  .why.fail {
    background: var(--bad-soft);
  }
  .why.notrun {
    background: var(--pending-soft);
  }
  .pair {
    display: grid;
    gap: 14px;
  }
  .side {
    display: grid;
    gap: 6px;
  }
  .lbl {
    justify-self: start;
    padding: 1px 10px;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 600;
    background: var(--sunken);
    color: var(--ink-2);
  }
  .lbl.after {
    background: var(--primary-soft);
    color: var(--primary);
  }
  .shot {
    display: block;
    width: 100%;
    padding: 0;
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    overflow: hidden;
    background: var(--sunken);
    cursor: zoom-in;
  }
  .shot img {
    display: block;
    width: 100%;
    height: auto;
    max-height: 55vh;
    object-fit: contain;
  }
  .shot-missing {
    display: grid;
    place-items: center;
    min-height: 80px;
    border: 1px dashed var(--line);
    border-radius: var(--r-m);
    color: var(--muted);
    font-size: 0.85rem;
  }
  .note,
  .none {
    margin: 0;
  }
  .toggle {
    justify-self: start;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 6px 10px 6px 6px;
    border: 0;
    border-radius: 8px;
    background: var(--sunken);
    color: var(--ink-2);
    font: inherit;
    cursor: pointer;
  }
  .chev {
    display: grid;
    transform: rotate(-90deg);
    transition: transform 0.15s;
  }
  .chev.open {
    transform: none;
  }
  @media (min-width: 900px) {
    .pair {
      grid-template-columns: 1fr 1fr;
      align-items: start;
    }
    .shot {
      width: fit-content;
      max-width: 100%;
    }
    .shot img {
      width: auto;
      max-width: 100%;
    }
  }
</style>
