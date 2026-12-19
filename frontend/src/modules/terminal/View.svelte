<script lang="ts">
  import TerminalView from '../../views/TerminalView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
</script>

<TerminalView {sites} />
