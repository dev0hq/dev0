<script lang="ts">
  import DoctorModal from '../../components/DoctorModal.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import { savePref } from '../../lib/ui';

  let { ctx, onClose }: { ctx: ShellContext; onClose: () => void } = $props();

  function handleNavigate(view: string, section?: string) {
    if (view === 'settings' && section) {
      savePref('settingsTab', section);
    }
    void ctx.selectView(view).then(() => {
      if (view === 'settings' && section) {
        ctx.emit('settings:tab', section);
      }
    });
  }
</script>

<DoctorModal
  open={true}
  {onClose}
  onNavigate={handleNavigate}
  onReport={(rep) => {
    let err = 0;
    let warn = 0;
    for (const chk of rep.checks ?? []) {
      if (chk.status === 'err') err++;
      else if (chk.status === 'warn') warn++;
    }
    ctx.setData('doctorIssues', { err, warn });
  }}
/>
