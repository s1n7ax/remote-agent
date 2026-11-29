<script lang="ts" module>
  import type { ComponentProps } from 'svelte';
  import Icon from './Icon.svelte';

  export type NavItem = { name: string; label: string; icon: ComponentProps<typeof Icon>['name']; link: string; on: boolean };
</script>

<script lang="ts">
  import Sheet from './Sheet.svelte';

  let { open = $bindable(false), items }: { open?: boolean; items: NavItem[] } = $props();
</script>

<Sheet bind:open title="More">
  <ul class="list">
    {#each items as n (n.name)}
      <li>
        <a class={{ on: n.on }} href={n.link} aria-current={n.on ? 'page' : undefined} onclick={() => (open = false)}>
          <Icon name={n.icon} size={24} /><span>{n.label}</span>
        </a>
      </li>
    {/each}
  </ul>
</Sheet>

<style>
  .list {
    list-style: none;
    margin: 0;
    padding: 0 0 var(--safe-b);
    display: grid;
    gap: 4px;
  }
  .list a {
    display: flex;
    align-items: center;
    gap: 14px;
    min-height: 56px;
    padding: 0 12px;
    border-radius: var(--r-m);
    color: var(--ink);
    text-decoration: none;
    font-size: 1.05rem;
    font-weight: 500;
  }
  .list a.on {
    background: var(--primary-soft);
    color: var(--primary);
  }
</style>
