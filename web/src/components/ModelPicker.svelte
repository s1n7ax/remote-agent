<script lang="ts">
  // The Model picker: where the run goes (Claude, ChatGPT plan, OpenRouter),
  // then that platform's models, then the effort, all open at once.
  import { app } from '../lib/app.svelte';
  import { blindWarning, seesImages } from '../lib/images';
  import { groupKey, modelGroups, switchTo } from '../lib/modelGroups';
  import type { AgentKind } from '../lib/types';
  import Chips from './Chips.svelte';
  import Segments from './Segments.svelte';

  let {
    agent,
    model,
    effort,
    onchange,
    disabled = false,
    images = 0,
    warn = true,
  }: {
    agent: AgentKind;
    model: string;
    effort: string;
    onchange: (v: { agent: AgentKind; model: string; effort: string }) => void;
    disabled?: boolean;
    /** How many images the ticket has (or will have); warns when the model cannot see them. */
    images?: number;
    /** Show the can't-see-images warning here; off when the caller shows it itself. */
    warn?: boolean;
  } = $props();

  const blind = $derived(images > 0 && !seesImages(app.state, agent, model));
  const groups = $derived(modelGroups(app.agents));
  // The chosen model's platform, even when its list no longer offers the model.
  const current = $derived(groups.find((g) => g.key === groupKey(agent, model)));
  const efforts = $derived(app.agent(agent)?.efforts ?? []);

  function setGroup(key: string) {
    const g = groups.find((x) => x.key === key);
    if (g) onchange(switchTo(g, model, effort, app.agent(g.agent)?.efforts ?? []));
  }
</script>

<div class="picker">
  <div class="field">
    <span class="k" aria-hidden="true">Runs on</span>
    <Segments label="Runs on" {disabled} options={groups.map((g) => ({ value: g.key, label: g.title }))} value={current?.key} onchange={setGroup} />
    {#if current?.note}<p class="note">{current.note}</p>{/if}
  </div>
  {#if current}
    <div class="field">
      <span class="k" aria-hidden="true">Model</span>
      <Chips
        label="Model"
        {disabled}
        options={current.models.map((m) => ({ value: m.id, label: m.label }))}
        value={model}
        onchange={(m) => onchange({ agent, model: m, effort })} />
    </div>
  {/if}
  {#if efforts.length}
    <div class="field">
      <span class="k" aria-hidden="true">Effort</span>
      <Segments label="Effort" {disabled} options={efforts.map((e) => ({ value: e, label: e }))} value={effort} onchange={(e) => onchange({ agent, model, effort: e })} />
    </div>
  {/if}
  {#if warn && blind}<p class="warn" role="status">{blindWarning(images)}</p>{/if}
</div>

<style>
  .picker {
    display: grid;
    gap: 12px;
  }
  .field {
    display: grid;
    gap: 6px;
  }
  /* Reads like the form's other labels (label.field). */
  .k {
    font-size: 0.86rem;
    font-weight: 500;
    color: var(--ink-2);
  }
  .note {
    margin: 0;
    font-size: 0.82rem;
    color: var(--muted);
  }
  .warn {
    margin: 0;
    padding: 8px 10px;
    border-radius: var(--r-m);
    background: var(--attention-soft);
    color: var(--attention-ink);
    font-size: 0.86rem;
  }
</style>
