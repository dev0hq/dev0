<script lang="ts">
  import DoctorModal from '../../components/DoctorModal.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx, onClose }: { ctx: ShellContext; onClose: () => void } = $props();
</script>

<DoctorModal
  open={true}
  {onClose}
  onNavigate={(view) => void ctx.selectView(view)}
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
