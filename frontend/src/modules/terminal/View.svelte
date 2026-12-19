<script lang="ts">
  import { onMount } from 'svelte';
  import TerminalView from '../../views/TerminalView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  interface OpenRequest {
    seq: number;
    workDir: string;
    title?: string;
    shell?: string;
  }

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
  const isActive = $derived(ctx.activeView === 'terminal');
  const termFontSize = $derived(Math.min(18, Math.max(12, Math.round(Number(ctx.cfg.fontSize) || 13))));

  let openSeq = 0;
  let openRequest = $state<OpenRequest | null>(null);

  onMount(() => {
    return ctx.on('terminal:open', (payload) => {
      let workDir = '';
      let title: string | undefined;
      let shell: string | undefined;
      if (typeof payload === 'string') {
        workDir = payload.trim();
      } else if (payload && typeof payload === 'object') {
        const obj = payload as { path?: unknown; workDir?: unknown; title?: unknown; shell?: unknown };
        if (typeof obj.workDir === 'string') workDir = obj.workDir.trim();
        else if (typeof obj.path === 'string') workDir = obj.path.trim();
        if (typeof obj.title === 'string' && obj.title.trim()) title = obj.title.trim();
        if (typeof obj.shell === 'string' && obj.shell.trim()) shell = obj.shell.trim();
      }
      if (!workDir) return;
      openRequest = { seq: ++openSeq, workDir, title, shell };
    });
  });
</script>

<TerminalView
  {sites}
  fontSize={termFontSize}
  {isActive}
  {openRequest}
  initialTargetId={ctx.windowTargetId}
  onLog={ctx.pushLog}
/>
