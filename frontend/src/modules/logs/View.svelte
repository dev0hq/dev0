<script lang="ts">
  import LogsView from '../../views/LogsView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<LogsView liveLogs={ctx.logs} onClear={ctx.clearLogs} />
