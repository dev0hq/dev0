<script lang="ts">
  import SshView from '../../views/SshView.svelte';
  import { savePref } from '../../lib/ui';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
  const isActive = $derived(ctx.activeView === 'ssh');
  const termFontSize = $derived(Math.min(18, Math.max(12, Math.round(Number(ctx.cfg.fontSize) || 13))));

  function openSafetySettings() {
    savePref('settingsTab', 'safety');
    ctx.emit('settings:tab', 'safety');
    void ctx.selectView('settings');
  }
</script>

<SshView
  onLog={ctx.pushLog}
  {isActive}
  fontSize={termFontSize}
  windowName={ctx.windowName}
  initialTargetId={ctx.windowTargetId}
  onPopoutTitleChange={(suffix) => ctx.emit('shell:popout-title', suffix)}
  onOpenSafetySettings={openSafetySettings}
/>
