<script lang="ts">
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    open: boolean;
    conn: DBConnection | null;
    busy?: boolean;
    onClose: () => void;
    onCreate: (
      connId: string,
      name: string,
      charset: string,
      collation: string,
      confirmProd: boolean,
    ) => Promise<boolean>;
  }

  let { open, conn, busy = false, onClose, onCreate }: Props = $props();

  let name = $state('');
  let charset = $state('');
  let collation = $state('');
  let confirmProd = $state(false);
  let formErr = $state('');

  const isMySQL = $derived(conn?.engine === 'mysql');
  const isProd = $derived(isProdEnv(conn?.env));

  $effect(() => {
    if (open) {
      name = '';
      charset = isMySQL ? 'utf8mb4' : '';
      collation = isMySQL ? 'utf8mb4_unicode_ci' : '';
      confirmProd = false;
      formErr = '';
    }
  });

  async function handleSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!conn) return;
    const trimmed = name.trim();
    if (!trimmed) {
      formErr = 'Enter a database name.';
      return;
    }
    if (!/^[A-Za-z0-9_$-]+$/.test(trimmed)) {
      formErr = 'Use only letters, numbers, underscores, hyphens, or $.';
      return;
    }
    if (isProd && !confirmProd) {
      formErr = 'Confirm production database creation before continuing.';
      return;
    }
    formErr = '';
    const ok = await onCreate(conn.id, trimmed, charset.trim(), collation.trim(), confirmProd);
    if (ok) {
      onClose();
    } else {
      formErr = 'Failed to create database. Check the error banner or SQL log.';
    }
  }
</script>

<UiDialog
  {open}
  {onClose}
  title="Create database"
  description={conn ? `Server: ${conn.label} (${conn.engine})` : undefined}
  width="440px"
  initialFocus="#new-db-name"
>
  <form class="stack" onsubmit={handleSubmit}>
    <UiFormField label="Database name" forId="new-db-name" required>
      <input id="new-db-name" class="ui-input mono" placeholder="app_local" autocomplete="off" bind:value={name} />
    </UiFormField>

    {#if isMySQL}
      <div class="form-grid-2">
        <UiFormField label="Charset" forId="new-db-charset">
          <input id="new-db-charset" class="ui-input mono" placeholder="utf8mb4" bind:value={charset} />
        </UiFormField>
        <UiFormField label="Collation" forId="new-db-collation">
          <input id="new-db-collation" class="ui-input mono" placeholder="utf8mb4_unicode_ci" bind:value={collation} />
        </UiFormField>
      </div>
    {:else if conn?.engine === 'postgres'}
      <UiFormField label="Encoding (optional)" forId="new-db-encoding" hint="Defaults to server encoding">
        <input id="new-db-encoding" class="ui-input mono" placeholder="UTF8" bind:value={charset} />
      </UiFormField>
    {/if}

    {#if isProd}
      <label class="prod-chk">
        <input type="checkbox" bind:checked={confirmProd} />
        <span>I understand this creates a database on a production server.</span>
      </label>
    {/if}

    {#if formErr}
      <div class="field-error" role="alert">{formErr}</div>
    {/if}

    <div class="form-actions">
      <UiButton onclick={onClose} disabled={busy}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" loading={busy} disabled={busy || !conn}>Create database</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .prod-chk {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--banner-prod-fg);
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    border-radius: var(--radius-md);
    padding: 8px 10px;
    cursor: pointer;
  }
  .prod-chk input {
    margin: 2px 0 0;
    flex: none;
  }
</style>
