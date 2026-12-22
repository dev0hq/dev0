<script lang="ts">
  import { onMount } from 'svelte';
  import TerminalView from '../../views/TerminalView.svelte';
  import type { DispatchRequest, OpenRequest, TerminalActionRequest } from '../../views/terminal/terminalHelpers';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
  const isActive = $derived(ctx.activeView === 'terminal');
  const termFontSize = $derived(Math.min(18, Math.max(12, Math.round(Number(ctx.cfg.fontSize) || 13))));

  let switchedWorkspace = $state('');
  const activeWorkspace = $derived.by(() => {
    if (switchedWorkspace) return switchedWorkspace;
    const raw = ctx.getData<unknown>('activeWorkspace', '');
    if (typeof raw === 'string' && raw.trim()) return raw.trim();
    return 'default';
  });

  let openSeq = 0;
  let openRequest = $state<OpenRequest | null>(null);
  let dispatchSeq = 0;
  let dispatchRequest = $state<DispatchRequest | null>(null);
  let actionSeq = 0;
  let actionRequest = $state<TerminalActionRequest | null>(null);

  onMount(() => {
    const offOpen = ctx.on('terminal:open', (payload) => {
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
    const offDispatch = ctx.on('terminal:dispatch', (payload) => {
      if (typeof payload === 'string' && payload.trim()) {
        dispatchRequest = { seq: ++dispatchSeq, command: payload.trim(), execute: true };
        return;
      }
      if (!payload || typeof payload !== 'object') return;
      const obj = payload as { command?: unknown; workDir?: unknown; execute?: unknown; newTab?: unknown };
      if (typeof obj.command !== 'string' || !obj.command.trim()) return;
      dispatchRequest = {
        seq: ++dispatchSeq,
        command: obj.command.trim(),
        workDir: typeof obj.workDir === 'string' && obj.workDir.trim() ? obj.workDir.trim() : undefined,
        execute: obj.execute !== false,
        newTab: Boolean(obj.newTab),
      };
    });
    const offAction = ctx.on('terminal:action', (payload) => {
      if (
        payload === 'new-tab' ||
        payload === 'split-horizontal' ||
        payload === 'split-vertical' ||
        payload === 'clear' ||
        payload === 'find'
      ) {
        actionRequest = { seq: ++actionSeq, action: payload };
      }
    });
    const offWorkspace = ctx.on('workspace:switched', (payload) => {
      if (typeof payload === 'string') switchedWorkspace = payload.trim();
      else if (payload && typeof payload === 'object') {
        const p = (payload as { path?: unknown }).path;
        if (typeof p === 'string') switchedWorkspace = p.trim();
      }
    });
    return () => {
      offOpen();
      offDispatch();
      offAction();
      offWorkspace();
    };
  });
</script>

<TerminalView
  {sites}
  fontSize={termFontSize}
  {isActive}
  workspaceKey={activeWorkspace}
  {openRequest}
  {dispatchRequest}
  {actionRequest}
  initialTargetId={ctx.windowTargetId}
  onLog={ctx.pushLog}
/>
