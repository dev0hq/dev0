<script lang="ts">
  import RedisView from '../../views/RedisView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<RedisView onLog={ctx.pushLog} safeModeDefault={ctx.cfg.safeModeDefault} />
