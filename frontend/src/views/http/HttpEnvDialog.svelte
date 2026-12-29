<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import { httpApi, type SessionVarView } from '../../modules/http/api';
  import type { HTTPEnvironment } from '../../lib/types';
  import { isSecretKeyName } from './httpHelpers';

  interface Props {
    open: boolean;
    environments: HTTPEnvironment[];
    sessionVars: SessionVarView[];
    initialTab?: 'envs' | 'session';
    onClose: () => void;
    onChanged: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, environments, sessionVars, initialTab = 'envs', onClose, onChanged, onLog }: Props = $props();

  let tab = $state<'envs' | 'session'>('envs');
  let selectedId = $state('');
  let editName = $state('');
  let rows = $state<Array<{ key: string; value: string }>>([]);
  let newSessKey = $state('');
  let newSessVal = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let prevOpen = false;

  const tabs = $derived<UiTabItem[]>([
    { id: 'envs', label: 'Environments', count: environments.length || undefined },
    { id: 'session', label: 'Session vars', count: sessionVars.length || undefined },
  ]);

  function loadEnvIntoForm(env: HTTPEnvironment | null) {
    if (!env) {
      selectedId = '';
      editName = '';
      rows = [{ key: 'baseUrl', value: 'http://127.0.0.1:8080' }];
      return;
    }
    selectedId = env.id;
    editName = env.name;
    const entries = Object.entries(env.variables ?? {});
    rows = entries.length > 0 ? entries.map(([key, value]) => ({ key, value })) : [{ key: '', value: '' }];
  }

  $effect(() => {
    if (open && !prevOpen) {
      errMsg = '';
      tab = initialTab;
      if (environments.length > 0) loadEnvIntoForm(environments[0]);
      else loadEnvIntoForm(null);
    }
    prevOpen = open;
  });

  async function saveEnv() {
    const name = editName.trim();
    if (!name || busy) return;
    busy = true;
    errMsg = '';
    const variables: Record<string, string> = {};
    for (const r of rows) {
      const k = r.key.trim();
      if (k) variables[k] = r.value;
    }
    try {
      const saved = await httpApi.saveHTTPEnvironment({ id: selectedId, name, variables });
      selectedId = saved.id;
      onChanged();
      onLog('http', 'ok', `Saved environment "${saved.name}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function deleteEnv(id: string) {
    if (!id || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.deleteHTTPEnvironment(id);
      if (selectedId === id) loadEnvIntoForm(null);
      onChanged();
      onLog('http', 'info', 'Deleted environment');
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function addSessionVar() {
    const k = newSessKey.trim();
    if (!k || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.setSessionVar(k, newSessVal);
      newSessKey = '';
      newSessVal = '';
      onChanged();
      onLog('http', 'ok', `Set session variable "${k}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function removeSessionVar(key: string) {
    if (busy) return;
    busy = true;
    try {
      await httpApi.deleteSessionVar(key);
      onChanged();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function clearAllSessionVars() {
    if (busy) return;
    busy = true;
    try {
      await httpApi.clearSessionVars();
      onChanged();
      onLog('http', 'info', 'Cleared session variables');
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Environments & Session Variables" width="680px">
  <div class="env-stack">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Environment dialog tabs"
      items={tabs}
      value={tab}
      onValueChange={(v) => (tab = v as 'envs' | 'session')}
    />

    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}

    {#if tab === 'envs'}
      <div class="env-grid">
        <div class="env-list">
          <UiButton size="sm" icon="plus" onclick={() => loadEnvIntoForm(null)}>New environment</UiButton>
          {#each environments as env (env.id)}
            <button
              type="button"
              class={['list-row env-item', { 'sel-row': Boolean(selectedId === env.id) }]}
              onclick={() => loadEnvIntoForm(env)}
            >
              <span class="truncate">{env.name}</span>
              <span class="mono muted">{Object.keys(env.variables ?? {}).length}</span>
            </button>
          {/each}
        </div>

        <div class="env-form">
          <input
            class="ui-input"
            type="text"
            aria-label="Environment name"
            placeholder="Environment name (e.g. Local, Staging)"
            bind:value={editName}
          />
          <p class="env-note muted">
            Use <code>{'{{var}}'}</code> in URL, headers, body, or auth. Sensitive keys (token/secret/password/api_key) are
            stored in your OS keyring via SecretRef (never plaintext in SQLite).
          </p>
          <div class="kv-list">
            {#each rows as row, idx (idx)}
              {const isSec = $derived(isSecretKeyName(row.key))}
              <div class="kv-edit-row">
                <input class="ui-input mono" placeholder="key" bind:value={row.key} />
                <input
                  class="ui-input mono"
                  type={isSec ? 'password' : 'text'}
                  placeholder={isSec ? 'Saved in OS keyring (enter to update)' : 'value'}
                  bind:value={row.value}
                />
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="close"
                  ariaLabel="Remove variable"
                  onclick={() => (rows = rows.filter((_, i) => i !== idx))}
                />
              </div>
            {/each}
          </div>
          <div class="env-actions">
            <UiButton size="sm" variant="ghost" icon="plus" onclick={() => (rows = [...rows, { key: '', value: '' }])}>
              Add variable
            </UiButton>
            <div class="row-gap-sm">
              {#if selectedId}
                <UiButton size="sm" variant="danger" disabled={busy} onclick={() => deleteEnv(selectedId)}>
                  Delete
                </UiButton>
              {/if}
              <UiButton size="sm" variant="primary" disabled={busy || !editName.trim()} onclick={saveEnv}>
                Save
              </UiButton>
            </div>
          </div>
        </div>
      </div>
    {:else}
      <p class="env-note muted">
        Session variables live in memory only, override environment variables, and are never written to SQLite history.
      </p>
      <form
        class="kv-edit-row"
        onsubmit={(e) => {
          e.preventDefault();
          void addSessionVar();
        }}
      >
        <input class="ui-input mono" placeholder="key (e.g. api_token)" bind:value={newSessKey} />
        <input
          class="ui-input mono"
          type={isSecretKeyName(newSessKey) ? 'password' : 'text'}
          placeholder="value"
          bind:value={newSessVal}
        />
        <UiButton size="sm" variant="primary" type="submit" disabled={busy || !newSessKey.trim()}>Set</UiButton>
      </form>
      {#if sessionVars.length === 0}
        <UiEmptyState
          icon="key"
          title="No active session variables"
          description="Set variables above or via extractors."
        />
      {:else}
        <div class="sess-list">
          {#each sessionVars as sv (sv.key)}
            <div class="sess-row mono">
              <span class="sess-key">{sv.key}</span>
              <span class="sess-val muted">{sv.value}</span>
              {#if sv.isSecret}<span class="sec-pill">secret</span>{/if}
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                ariaLabel={`Remove ${sv.key}`}
                onclick={() => removeSessionVar(sv.key)}
              />
            </div>
          {/each}
        </div>
        <div class="env-actions">
          <span></span>
          <UiButton size="sm" variant="ghost" icon="trash" disabled={busy} onclick={clearAllSessionVars}>
            Clear all session vars
          </UiButton>
        </div>
      {/if}
    {/if}
  </div>
</UiDialog>

<style>
  .env-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .env-grid {
    display: grid;
    grid-template-columns: 180px minmax(0, 1fr);
    gap: 12px;
    min-height: 260px;
  }
  .env-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    border-right: 1px solid var(--border);
    padding-right: 10px;
  }
  .env-item {
    justify-content: space-between;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    cursor: pointer;
    font-size: 0.8571rem;
  }
  .env-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .env-note {
    margin: 0;
    font-size: 0.7857rem;
    line-height: 1.4;
  }
  .kv-list,
  .sess-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
  }
  .kv-edit-row {
    display: grid;
    grid-template-columns: 1fr 1fr auto;
    gap: 6px;
    align-items: center;
  }
  .sess-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .sess-key {
    font-weight: 600;
  }
  .sess-val {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sec-pill {
    font-size: 0.7143rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--accent);
  }
  .env-actions {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
  }
</style>
