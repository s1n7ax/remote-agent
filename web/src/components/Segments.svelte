<script lang="ts" generics="T extends string">
  // A one-line switch of a few short options sharing the row equally; for
  // longer or growing lists use Chips, which wrap.
  let {
    options,
    value,
    onchange,
    label,
    disabled = false,
  }: {
    options: { value: T; label: string }[];
    value: T | undefined;
    onchange: (v: T) => void;
    label: string;
    disabled?: boolean;
  } = $props();
</script>

<div class="seg" role="radiogroup" aria-label={label}>
  {#each options as o (o.value)}
    <button class={{ on: o.value === value }}
      type="button"
      role="radio"
      aria-checked={o.value === value}
      title={o.label}
      {disabled}
      onclick={() => o.value !== value && onchange(o.value)}>{o.label}</button>
  {/each}
</div>

<style>
  .seg {
    display: flex;
    gap: 3px;
    padding: 3px;
    border-radius: var(--r-m);
    background: var(--sunken);
  }
  /* Each option is as wide as its text, plus an equal share of the rest. */
  button {
    flex: 1 1 auto;
    min-width: 0;
    min-height: 36px;
    padding: 0 6px;
    border: 0;
    border-radius: calc(var(--r-m) - 3px);
    background: none;
    color: var(--ink-2);
    font-size: 0.88rem;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    cursor: pointer;
  }
  button.on {
    background: var(--raised);
    color: var(--ink);
    font-weight: 600;
    box-shadow: 0 1px 2px rgb(10 16 26 / 14%);
  }
  button:disabled {
    opacity: 0.55;
  }
</style>
