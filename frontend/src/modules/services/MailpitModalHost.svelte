<script lang="ts">
  import MailpitModal from '../../components/MailpitModal.svelte';
  import { servicesApi } from './api';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx, onClose }: { ctx: ShellContext; onClose: () => void } = $props();

  async function refreshMailpit() {
    await ctx.runDeduped('mailpit', async () => {
      try {
        ctx.setData('mailpitUnread', await servicesApi.mailpitUnread());
      } catch {
        // Mailpit may be stopped; keep last count.
      }
    });
  }
</script>

<MailpitModal open={true} {onClose} onChanged={refreshMailpit} onLog={ctx.pushLog} />
