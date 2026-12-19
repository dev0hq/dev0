<script lang="ts">
  import SettingsView from '../../views/SettingsView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx }: { ctx: ShellContext } = $props();
</script>

<SettingsView
  cfg={ctx.cfg}
  paths={ctx.paths}
  version={ctx.version}
  platform={ctx.platform}
  goVersion={ctx.goVersion}
  modules={ctx.modules}
  onApplyAppearance={ctx.applyAppearance}
  onSave={async (next) => {
    await ctx.saveConfig(next);
  }}
  onImported={ctx.onConfigImported}
  onToggleModule={ctx.toggleModule}
  onLog={ctx.pushLog}
  saveState={ctx.saveState}
/>
