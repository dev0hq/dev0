<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiPopover } from '../../components/ui';
  import type { ServiceStatus } from '../../lib/types';

  interface Props {
    svc: ServiceStatus;
    displayPort: number;
    portEditId: string;
    portEditVal: string;
    busy: string;
    onOpenPortEdit: (svc: ServiceStatus) => void;
    onClosePortEdit: () => void;
    onPortValChange: (val: string) => void;
    onSavePort: (id: string) => Promise<boolean>;
    onCopyAddress: (port: number) => void;
  }

  let {
    svc,
    displayPort,
    portEditId,
    portEditVal,
    busy,
    onOpenPortEdit,
    onClosePortEdit,
    onPortValChange,
    onSavePort,
    onCopyAddress,
  }: Props = $props();

  let portInputEl: HTMLInputElement | undefined = $state();
</script>

<div class="port-cell">
  <UiPopover
    open={portEditId === svc.id}
    onOpenChange={(next) => {
      if (next) {
        onOpenPortEdit(svc);
      } else if (portEditId === svc.id) {
        onClosePortEdit();
      }
    }}
    ariaLabel="Edit port for {svc.name}"
    contentClass="port-popover-inner"
    onOpenAutoFocus={(e) => {
      e.preventDefault();
      queueMicrotask(() => {
        portInputEl?.focus();
        portInputEl?.select();
      });
    }}
  >
    {#snippet trigger({ props })}
      <button
        {...props}
        class={['mono port-link', { editing: Boolean(portEditId === svc.id) }]}
        type="button"
        disabled={busy !== ''}
        title="Change port"
      >
        {svc.activePort || svc.ports.join(', ')}
      </button>
    {/snippet}
    <div class="port-edit-row">
      <input
        bind:this={portInputEl}
        class="port-in ui-input"
        type="number"
        aria-label="Port number for {svc.name}"
        min="1"
        max="65535"
        disabled={busy !== ''}
        value={portEditVal}
        oninput={(e) => onPortValChange((e.currentTarget as HTMLInputElement).value)}
        onkeydown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            void onSavePort(svc.id);
          }
        }}
      />
      <button
        class="btn btn-sm btn-primary"
        type="button"
        disabled={busy !== ''}
        onclick={() => void onSavePort(svc.id)}
      >
        Set
      </button>
      <button class="btn-icon sm" type="button" aria-label="Cancel port edit" onclick={() => onClosePortEdit()}>
        <Icon name="close" size={12} />
      </button>
    </div>
  </UiPopover>
  {#if displayPort > 0}
    <button
      class="btn-icon sm"
      type="button"
      aria-label="Copy 127.0.0.1:{displayPort}"
      title="Copy 127.0.0.1:{displayPort}"
      onclick={() => onCopyAddress(displayPort)}
    >
      <Icon name="copy" size={12} />
    </button>
  {/if}
</div>

<style>
  .port-cell {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 2px;
    max-width: 100%;
  }
  .port-link {
    color: var(--text);
    text-decoration: underline dotted var(--border-strong);
    text-underline-offset: 2px;
    padding: 2px 4px;
    border-radius: var(--radius-sm);
  }
  .port-link:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .port-link.editing {
    background: var(--surface-2);
    color: var(--accent);
    text-decoration: none;
  }
  .port-edit-row {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .port-in {
    width: 84px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
  }
</style>
