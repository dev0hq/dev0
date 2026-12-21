<script lang="ts">
  import ReviewsView from '../../views/ReviewsView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
</script>

<ReviewsView
  {sites}
  onLog={ctx.pushLog}
  onSitesChanged={() => ctx.emit('sites:refresh')}
  onAwaitingCountChange={(count) => ctx.setData('reviews:awaitingCount', count)}
/>
