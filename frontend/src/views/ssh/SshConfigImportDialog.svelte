<script lang="ts">
  import { untrack } from 'svelte';
  import { UiButton, UiDialog } from '../../components/ui';
  import { sshApi } from '../../modules/ssh/api';
  import type { SSHConfigHost, SSHHost } from '../../lib/types';

  interface Props {
    open: boolean;
    existingHosts: SSHHost[];
    onClose: () => void;
    onImported: (addedCount: number) => void | Promise<void>;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, existingHosts, onClose, onImported, onLog }: Props = $props();

  let loading = $state(false);
  let importing = $state(false);
  let error = $state('');
  let entries = $state.raw<SSHConfigHost[]>([]);
  let selected = $state<string[]>([]);
  let wasOpen = false;

  const existingLabels = $derived(new Set(existingHosts.map((h) => h.label.toLowerCase())));

  function extractJumpTarget(proxyJump?: string): string {
    let raw = (proxyJump ?? '').trim();
    if (!raw || raw.toLowerCase() === 'none') return '';
    const comma = raw.indexOf(',');
    if (comma >= 0) raw = raw.slice(0, comma).trim();
    const at = raw.lastIndexOf('@');
    if (at >= 0) raw = raw.slice(at + 1);
    if (raw.startsWith('[')) {
      const end = raw.indexOf(']');
      if (end > 1) return raw.slice(1, end).trim();
    }
    const colon = raw.lastIndexOf(':');
    if (colon > 0 && raw.indexOf(':') === colon) {
      raw = raw.slice(0, colon);
    }
    return raw.trim();
  }

  async function scan() {
    loading = true;
    error = '';
    try {
      const list = await sshApi.listSSHConfigHosts();
      entries = list ?? [];
      selected = entries.filter((e) => !existingLabels.has(e.alias.toLowerCase())).map((e) => e.alias);
    } catch (err) {
      error = String(err);
      entries = [];
      selected = [];
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    const isOpen = open;
    untrack(() => {
      if (isOpen && !wasOpen) {
        void scan();
      }
      wasOpen = isOpen;
    });
  });

  function toggleAlias(alias: string) {
    selected = selected.includes(alias) ? selected.filter((a) => a !== alias) : [...selected, alias];
  }

  function selectAllNew() {
    selected = entries.filter((e) => !existingLabels.has(e.alias.toLowerCase())).map((e) => e.alias);
  }

  async function importSelected() {
    const picks = entries.filter((e) => selected.includes(e.alias));
    if (picks.length === 0 || importing) return;
    importing = true;
    error = '';
    const labelToId = new Map<string, string>();
    for (const h of existingHosts) {
      labelToId.set(h.label.toLowerCase(), h.id);
    }
    const savedWithJump: Array<{ saved: SSHHost; proxyJump: string }> = [];
    let added = 0;
    try {
      for (const e of picks) {
        const jumpTarget = extractJumpTarget(e.proxyJump);
        const jumpId = jumpTarget ? (labelToId.get(jumpTarget.toLowerCase()) ?? '') : '';
        const draft: SSHHost = {
          id: '',
          label: e.alias,
          host: e.hostName || e.alias,
          port: e.port > 0 ? e.port : 22,
          username: e.user ?? '',
          authType: e.identityFile ? 'key' : 'agent',
          keyPath: e.identityFile ?? '',
          secretRef: '',
          jumpHostId: jumpId,
          folder: '',
          env: 'staging',
        };
        const saved = await sshApi.saveSSHHost(draft, '');
        labelToId.set(saved.label.toLowerCase(), saved.id);
        if (e.proxyJump && !jumpId) {
          savedWithJump.push({ saved, proxyJump: e.proxyJump });
        }
        added++;
      }
      // Second pass: wire ProxyJump targets imported in the same batch.
      for (const item of savedWithJump) {
        const jumpTarget = extractJumpTarget(item.proxyJump);
        const resolvedId = jumpTarget ? (labelToId.get(jumpTarget.toLowerCase()) ?? '') : '';
        if (resolvedId && resolvedId !== item.saved.id) {
          await sshApi.saveSSHHost({ ...item.saved, jumpHostId: resolvedId }, '');
        }
      }
      onLog('ssh', 'ok', `Imported ${added} host${added === 1 ? '' : 's'} from ~/.ssh/config`);
      await onImported(added);
      onClose();
    } catch (err) {
      error = String(err);
      onLog('ssh', 'err', `SSH config import failed: ${error}`);
    } finally {
      importing = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Import from ~/.ssh/config" level="modal" width="600px" dismissible={!importing}>
  <div class="cfg-stack">
    <div class="cfg-bar">
      <span class="muted">
        {#if loading}
          Scanning ~/.ssh/config…
        {:else}
          {entries.length} host{entries.length === 1 ? '' : 's'} found ({selected.length} selected)
        {/if}
      </span>
      <div class="cfg-bar-acts">
        <UiButton size="sm" variant="ghost" disabled={loading || importing} onclick={scan}>Rescan</UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          disabled={loading || importing || entries.length === 0}
          onclick={selectAllNew}
        >
          Select new
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          disabled={loading || importing || selected.length === 0}
          onclick={() => (selected = [])}
        >
          Clear
        </UiButton>
      </div>
    </div>

    {#if error}
      <div class="field-error" role="alert">{error}</div>
    {/if}

    <div class="cfg-list">
      {#if !loading && entries.length === 0 && !error}
        <div class="cfg-empty muted">No concrete host entries found in ~/.ssh/config.</div>
      {:else}
        {#each entries as entry (entry.alias)}
          {const exists = $derived(existingLabels.has(entry.alias.toLowerCase()))}
          <label class="cfg-row">
            <input
              type="checkbox"
              checked={selected.includes(entry.alias)}
              disabled={importing}
              onchange={() => toggleAlias(entry.alias)}
            />
            <span class="cfg-main">
              <span class="cfg-alias mono">{entry.alias}</span>
              <span class="cfg-target mono muted">
                {entry.user ? `${entry.user}@` : ''}{entry.hostName}:{entry.port || 22}
              </span>
            </span>
            <span class="cfg-badges">
              {#if entry.proxyJump}
                <span class="badge mono">jump: {entry.proxyJump}</span>
              {/if}
              {#if exists}
                <span class="badge">saved</span>
              {/if}
            </span>
          </label>
        {/each}
      {/if}
    </div>

    <div class="cfg-foot">
      <UiButton size="sm" variant="ghost" disabled={importing} onclick={onClose}>Cancel</UiButton>
      <UiButton
        size="sm"
        variant="primary"
        loading={importing}
        disabled={loading || importing || selected.length === 0}
        onclick={importSelected}
      >
        {importing ? 'Importing…' : `Import selected (${selected.length})`}
      </UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .cfg-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .cfg-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.8571rem;
  }
  .cfg-bar-acts {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .cfg-list {
    max-height: 280px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    display: flex;
    flex-direction: column;
  }
  .cfg-empty {
    padding: 16px 12px;
    font-size: 0.8571rem;
    text-align: center;
  }
  .cfg-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 10px;
    border-bottom: 1px solid var(--border);
    cursor: pointer;
    font-size: 0.8571rem;
  }
  .cfg-row:last-child {
    border-bottom: none;
  }
  .cfg-row:hover {
    background: var(--surface-hover);
  }
  .cfg-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }
  .cfg-alias {
    font-weight: 600;
    color: var(--text);
  }
  .cfg-target {
    font-size: 0.7857rem;
  }
  .cfg-badges {
    display: flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .cfg-foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
