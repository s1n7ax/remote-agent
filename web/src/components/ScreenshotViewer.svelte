<script lang="ts">
  import { artifactUrl } from '../lib/api';
  import FullScreen from './FullScreen.svelte';
  import ZoomStage from './ZoomStage.svelte';

  // The screenshot viewer: full screen, one of `items` at a time. Pinch, double
  // tap or the mouse wheel zoom, dragging moves while zoomed in, and a swipe
  // (not zoomed in) or the arrow keys move between the items. index null keeps
  // it closed.
  let {
    items,
    index = $bindable(null),
    label = 'Screenshot',
  }: {
    items: { id: string; caption?: string }[];
    index?: number | null;
    label?: string;
  } = $props();

  let chrome = $state(true);
  const item = $derived(index === null ? null : items[index]);

  function go(dir: 1 | -1): void {
    if (index === null) return;
    const next = index + dir;
    if (next >= 0 && next < items.length) index = next;
  }
</script>

<FullScreen
  open={!!item}
  bind:chrome
  caption={item?.caption ?? label}
  detail={items.length > 1 && index !== null ? ` · ${index + 1} / ${items.length}` : ''}
  at={index ?? 0}
  count={items.length}
  ongo={go}
  onclose={() => (index = null)}
>
  {#if item}
    <ZoomStage src={artifactUrl(item.id)} alt="{item.caption ?? label} enlarged" onswipe={go} ontap={() => (chrome = !chrome)} />
  {/if}
</FullScreen>
