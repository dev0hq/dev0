<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';

  interface Props {
    editingId: string;
    label: string;
    cron: string;
    backupDir: string;
    keepLast: number;
    enabled: boolean;
    passphrase: string;
    saving: boolean;
    onSubmit: () => void;
    onCancel: () => void;
  }

  let {
    editingId,
    label = $bindable(),
    cron = $bindable(),
    backupDir = $bindable(),
    keepLast = $bindable(),
    enabled = $bindable(),
    passphrase = $bindable(),
    saving,
    onSubmit,
    onCancel,
  }: Props = $props();

  const cronPresets = [
    { label: 'Hourly', expr: '0 * * * *' },
    { label: 'Daily 02:00', expr: '0 2 * * *' },
    { label: 'Weekly Sun', expr: '0 3 * * 0' },
  ];
</script>

<form
  class="bs-form"
  onsubmit={(e) => {
    e.preventDefault();
    onSubmit();
  }}
>
  <div class="inline-banner warn bs-key-warn">
    <Icon name="key" size={13} />
    <span>
      Encryption passphrases are stored exclusively in your OS keyring under an opaque reference. Zero plaintext
      passphrases are written to SQLite or config files.
    </span>
  </div>

  <div class="bs-grid">
    <label class="bs-field">
      <span>Label</span>
      <input class="ui-input" type="text" placeholder="Nightly encrypted dump" bind:value={label} />
    </label>
    <label class="bs-field">
      <span>Cron expression</span>
      <input class="ui-input mono" type="text" placeholder="0 2 * * *" required bind:value={cron} />
    </label>
    <label class="bs-field">
      <span>Backup directory (optional)</span>
      <input class="ui-input mono" type="text" placeholder="Default backup directory" bind:value={backupDir} />
    </label>
    <label class="bs-field">
      <span>Keep last</span>
      <input class="ui-input mono" type="number" min="1" max="365" bind:value={keepLast} />
    </label>
    <label class="bs-field">
      <span>Passphrase {editingId ? '(blank keeps keyring entry)' : '(required)'}</span>
      <input
        class="ui-input mono"
        type="password"
        autocomplete="new-password"
        placeholder={editingId ? '••••••••' : 'Strong passphrase'}
        required={!editingId}
        bind:value={passphrase}
      />
    </label>
    <label class="bs-chk">
      <input type="checkbox" bind:checked={enabled} />
      <span>Schedule enabled</span>
    </label>
  </div>

  <div class="bs-presets">
    <span class="muted">Presets:</span>
    {#each cronPresets as p (p.expr)}
      <button type="button" class="bs-preset mono" onclick={() => (cron = p.expr)}>{p.label}</button>
    {/each}
  </div>

  <div class="bs-form-actions">
    <UiButton size="sm" variant="ghost" onclick={onCancel}>Cancel</UiButton>
    <UiButton size="sm" variant="primary" icon="save" type="submit" disabled={saving} loading={saving}>
      {editingId ? 'Update schedule' : 'Create schedule'}
    </UiButton>
  </div>
</form>

<style>
  .bs-form {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 10px 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--border-strong);
    flex: none;
  }
  .bs-key-warn {
    display: flex;
    align-items: flex-start;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .bs-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 8px;
  }
  .bs-field {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .bs-chk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text);
    align-self: end;
    height: var(--input-h-sm);
    cursor: pointer;
  }
  .bs-presets {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .bs-preset {
    padding: 2px 7px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--text-2);
    font-size: 0.7143rem;
    cursor: pointer;
  }
  .bs-preset:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .bs-form-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }
</style>
