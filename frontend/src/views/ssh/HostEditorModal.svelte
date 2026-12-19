<script lang="ts">
  import type { SSHHost } from '../../lib/types';

  interface Props {
    open: boolean;
    editingExisting: boolean;
    hostForm: SSHHost;
    hostSecret: string;
    hosts: SSHHost[];
    onClose: () => void;
    onSave: () => void;
    onDelete: (host: SSHHost) => void;
    onPickKey: () => void;
    onFormChange: (next: SSHHost) => void;
    onSecretChange: (val: string) => void;
  }

  let {
    open,
    editingExisting,
    hostForm,
    hostSecret,
    hosts,
    onClose,
    onSave,
    onDelete,
    onPickKey,
    onFormChange,
    onSecretChange,
  }: Props = $props();

  function patch(fields: Partial<SSHHost>) {
    onFormChange({ ...hostForm, ...fields });
  }
</script>

{#if open}
  <div class="veil" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
    <div class="modal" role="dialog" aria-modal="true" aria-label={editingExisting ? 'Edit SSH host' : 'New SSH host'}>
      <h2>{editingExisting ? `Edit ${hostForm.label}` : 'New SSH host'}</h2>
      <div class="form-grid">
        <label class="field"><span>Label</span><input placeholder="Prod Web 1" value={hostForm.label} oninput={(e) => patch({ label: (e.currentTarget as HTMLInputElement).value })} /></label>
        <label class="field"><span>Folder / Group</span><input placeholder="Production, Clients…" value={hostForm.folder} oninput={(e) => patch({ folder: (e.currentTarget as HTMLInputElement).value })} /></label>
        <label class="field"><span>Hostname / IP</span><input class="mono" placeholder="203.0.113.10" value={hostForm.host} oninput={(e) => patch({ host: (e.currentTarget as HTMLInputElement).value })} /></label>
        <label class="field"><span>Port</span><input class="mono" type="number" value={hostForm.port} oninput={(e) => patch({ port: Number((e.currentTarget as HTMLInputElement).value) || 22 })} /></label>
        <label class="field"><span>Username</span><input class="mono" placeholder="deploy" value={hostForm.username} oninput={(e) => patch({ username: (e.currentTarget as HTMLInputElement).value })} /></label>
        <label class="field">
          <span>Environment</span>
          <select value={hostForm.env} onchange={(e) => patch({ env: (e.currentTarget as HTMLSelectElement).value as SSHHost['env'] })}>
            <option value="local">local</option>
            <option value="staging">staging</option>
            <option value="production">production</option>
          </select>
        </label>
        <label class="field">
          <span>Auth method</span>
          <select value={hostForm.authType} onchange={(e) => patch({ authType: (e.currentTarget as HTMLSelectElement).value as SSHHost['authType'] })}>
            <option value="key">SSH private key</option>
            <option value="password">Password</option>
          </select>
        </label>
        <label class="field">
          <span>Jump / Bastion host</span>
          <select value={hostForm.jumpHostId} onchange={(e) => patch({ jumpHostId: (e.currentTarget as HTMLSelectElement).value })}>
            <option value="">None (direct)</option>
            {#each hosts.filter((h) => h.id !== hostForm.id) as j (j.id)}
              <option value={j.id}>{j.label}</option>
            {/each}
          </select>
        </label>
        <label class="field" style="grid-column:1 / 3;">
          <span>SSH key path (optional)</span>
          <div class="inline">
            <input class="mono" style="flex:1;min-width:0;" placeholder="C:\Users\you\.ssh\id_ed25519" value={hostForm.keyPath} oninput={(e) => patch({ keyPath: (e.currentTarget as HTMLInputElement).value })} />
            <button class="btn btn-sm" type="button" onclick={onPickKey}>Browse</button>
          </div>
        </label>
        <label class="field" style="grid-column:1 / 3;">
          <span>Password / key passphrase (Windows Credential Manager)</span>
          <input
            type="password"
            placeholder={editingExisting ? 'Leave blank to keep saved secret' : 'Optional passphrase or password'}
            value={hostSecret}
            oninput={(e) => onSecretChange((e.currentTarget as HTMLInputElement).value)}
          />
        </label>
      </div>
      <div class="modal-foot">
        {#if editingExisting}
          <button class="btn danger-btn" type="button" onclick={() => onDelete(hostForm)}>Delete</button>
        {/if}
        <div class="actions" style="margin-left:auto;">
          <button class="btn" type="button" onclick={onClose}>Cancel</button>
          <button class="btn btn-primary" type="button" disabled={!hostForm.label.trim() || !hostForm.host.trim()} onclick={onSave}>
            {editingExisting ? 'Save changes' : 'Create host'}
          </button>
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .veil { position: fixed; inset: 0; z-index: 80; background: var(--overlay); display: grid; place-items: center; }
  .modal { width: min(560px, 94vw); background: var(--surface); border: 1px solid var(--border-strong); border-radius: 8px; padding: 18px; display: flex; flex-direction: column; gap: 14px; box-shadow: var(--shadow-lg); }
  .modal h2 { margin: 0; font-size: 16px; }
  .form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
  .field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-2); }
  .field input, .field select { height: 32px; padding: 0 8px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .modal-foot { display: flex; align-items: center; gap: 8px; }
  .inline { display: flex; gap: 6px; align-items: center; }
  .danger-btn { color: var(--red); border-color: var(--red-border); }
  @media (max-width: 980px) { .form-grid { grid-template-columns: 1fr; } }
</style>
