<script lang="ts">
  import ServicesView from '../../views/ServicesView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { ServiceStatus } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();

  const services = $derived(ctx.getData<ServiceStatus[]>('services', []));
  const mailpitUnread = $derived(ctx.getData<number>('mailpitUnread', 0));
</script>

<ServicesView
  {services}
  bindAddress={ctx.cfg.bindAddress}
  tld={ctx.cfg.tld}
  safeMode={ctx.cfg.safeModeDefault}
  activePhp={ctx.cfg.activePhp ?? ''}
  {mailpitUnread}
  onOpenMailpit={() => ctx.openModal('mailpit')}
  onUpdate={(next) => ctx.setData('services', next)}
  onLog={ctx.pushLog}
/>
