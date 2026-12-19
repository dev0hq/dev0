<script lang="ts">
  import HttpView from '../../views/HttpView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
</script>

<HttpView {sites} onLog={ctx.pushLog} />
