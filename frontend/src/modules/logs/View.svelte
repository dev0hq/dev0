<script lang="ts">
  import LogsView from '../../views/LogsView.svelte';
  import { logStore } from '../../lib/logStore.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<LogsView liveLogs={logStore.items} onClear={ctx.clearLogs} onLog={ctx.pushLog} />
