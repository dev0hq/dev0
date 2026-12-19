<script lang="ts">
  import DoctorModal from '../../components/DoctorModal.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { ctx, onClose }: { ctx: ShellContext; onClose: () => void } = $props();
</script>

<DoctorModal open={true} {onClose} onNavigate={(view) => void ctx.selectView(view)} />
