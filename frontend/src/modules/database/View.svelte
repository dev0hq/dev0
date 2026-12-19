<script lang="ts">
  import DatabaseView from '../../views/DatabaseView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<DatabaseView
  onLog={ctx.pushLog}
  safeModeDefault={ctx.cfg.safeModeDefault}
  windowName={ctx.windowName}
  initialTargetId={ctx.windowTargetId}
  onPopoutTitleChange={(suffix) => ctx.emit('shell:popout-title', suffix)}
/>
