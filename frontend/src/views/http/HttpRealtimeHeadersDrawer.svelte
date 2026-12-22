<script lang="ts">
  import { UiFormField, UiSelect } from '../../components/ui';
  import HttpKvTable from './HttpKvTable.svelte';
  import { AUTH_OPTIONS, type HttpAuthType, type KvRow } from './httpHelpers';

  interface Props {
    authType: HttpAuthType;
    authUser: string;
    authToken: string;
    authHeader: string;
    headerRows: KvRow[];
    onAuthTypeChange: (v: HttpAuthType) => void;
    onAuthUserChange: (v: string) => void;
    onAuthTokenChange: (v: string) => void;
    onAuthHeaderChange: (v: string) => void;
    onHeaderRowsChange: (rows: KvRow[]) => void;
  }

  let {
    authType,
    authUser,
    authToken,
    authHeader,
    headerRows,
    onAuthTypeChange,
    onAuthUserChange,
    onAuthTokenChange,
    onAuthHeaderChange,
    onHeaderRowsChange,
  }: Props = $props();
</script>

<div class="rt-drawer" role="region" aria-label="Realtime headers and authentication">
  <div class="rt-auth-row">
    <UiFormField label="Auth" forId="rt-auth-type">
      <UiSelect
        id="rt-auth-type"
        compact
        ariaLabel="Realtime auth type"
        items={AUTH_OPTIONS}
        value={authType}
        onValueChange={(v) => onAuthTypeChange(v as HttpAuthType)}
      />
    </UiFormField>
    {#if authType === 'basic'}
      <UiFormField label="Username" forId="rt-auth-user">
        <input
          id="rt-auth-user"
          class="ui-input sm-in"
          placeholder="Username"
          value={authUser}
          oninput={(e) => onAuthUserChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    {/if}
    {#if authType === 'api-key'}
      <UiFormField label="Header" forId="rt-auth-hdr">
        <input
          id="rt-auth-hdr"
          class="ui-input mono sm-in"
          placeholder="X-Api-Key"
          value={authHeader}
          oninput={(e) => onAuthHeaderChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    {/if}
    {#if authType !== 'none'}
      <div class="flex-1 min-w-0">
        <UiFormField label={authType === 'bearer' ? 'Bearer token' : 'Secret / password'} forId="rt-auth-token">
          <input
            id="rt-auth-token"
            class="ui-input mono sm-in"
            type="password"
            placeholder={authType === 'bearer' ? 'Token or {{api_token}}' : 'Secret'}
            value={authToken}
            oninput={(e) => onAuthTokenChange((e.currentTarget as HTMLInputElement).value)}
          />
        </UiFormField>
      </div>
    {/if}
  </div>
  <div class="rt-hdr-kv">
    <HttpKvTable
      rows={headerRows}
      keyPlaceholder="Custom header"
      valuePlaceholder={'Value (supports {{var}})'}
      addLabel="Add header"
      ariaLabel="Realtime custom headers"
      onChange={onHeaderRowsChange}
    />
  </div>
</div>

<style>
  .rt-drawer {
    display: flex;
    flex-direction: column;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    max-height: 220px;
    overflow: auto;
  }
  .rt-auth-row {
    display: flex;
    align-items: flex-end;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px 12px 4px;
  }
  .rt-hdr-kv {
    border-top: 1px solid var(--border);
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    width: 100%;
  }
</style>
