<script lang="ts">
  import SshView from '../../views/SshView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<SshView onLog={ctx.pushLog} />
