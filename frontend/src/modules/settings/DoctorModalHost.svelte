<script lang="ts">
  import DoctorModal from '../../components/DoctorModal.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';

  let { onClose }: { ctx: ShellContext; onClose: () => void } = $props();
</script>

<DoctorModal open={true} {onClose} />
