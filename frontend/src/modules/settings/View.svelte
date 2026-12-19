<script lang="ts">
  import { onMount } from 'svelte';
  import SettingsView from '../../views/SettingsView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
  const isActive = $derived(ctx.activeView === 'settings');
  let tabReqSeq = 0;
  let tabRequest = $state<{ seq: number; tab: string } | null>(null);

  onMount(() => {
    return ctx.on('settings:tab', (payload) => {
      if (typeof payload === 'string' && payload.trim()) {
        tabRequest = { seq: ++tabReqSeq, tab: payload.trim() };
      }
    });
  });
</script>

<SettingsView
  cfg={ctx.cfg}
  paths={ctx.paths}
  version={ctx.version}
  platform={ctx.platform}
  goVersion={ctx.goVersion}
  modules={ctx.modules}
  {isActive}
  {tabRequest}
  onApplyAppearance={ctx.applyAppearance}
  onSave={async (next) => {
    return (await ctx.saveConfig(next)) !== null;
  }}
  onImported={ctx.onConfigImported}
  onLog={ctx.pushLog}
  saveState={ctx.saveState}
/>
