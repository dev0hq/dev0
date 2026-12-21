<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';

  interface Props {
    profileExport: string;
    onCopy: () => void;
    onSaveFile: () => void;
    onClose: () => void;
  }

  let { profileExport, onCopy, onSaveFile, onClose }: Props = $props();
  let exportPanelEl = $state<HTMLElement | undefined>(undefined);

  export function scrollIntoView() {
    exportPanelEl?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }
</script>

<section class="settings-section" bind:this={exportPanelEl}>
  <div class="section-head">
    <h2 class="section-title">Secret-free profile export</h2>
    <div class="row-gap-sm">
      <UiButton size="sm" icon="copy" onclick={onCopy}>Copy</UiButton>
      {#if coreApi.isDesktop()}
        <UiButton variant="primary" size="sm" icon="save" onclick={onSaveFile}>Save file…</UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close export" onclick={onClose} />
    </div>
  </div>
  <div class="section-body">
    <textarea
      class="ui-textarea mono w-full readonly-area"
      aria-label="Secret-free profile export JSON"
      readonly
      value={profileExport}></textarea>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .readonly-area {
    min-height: 148px;
    resize: vertical;
  }
</style>
