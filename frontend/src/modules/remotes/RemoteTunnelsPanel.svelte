<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { isLoopbackBind, isProdEnv, type Devbox, type TunnelValidationResult } from './api';

  interface Props {
    devbox: Devbox;
    validation: TunnelValidationResult | null;
    validating: boolean;
    onValidate: () => void;
  }

  let { devbox, validation, validating, onValidate }: Props = $props();

  const prod = $derived(isProdEnv(devbox.env));
  const tunnels = $derived(devbox.tunnels ?? []);
</script>

<section class="rm-section">
  <div class="section-head">
    <div class="row-gap-sm">
      <h3 class="section-title">Tunnels matrix</h3>
      <span class="mono muted rm-count">{tunnels.length}</span>
      {#if validation}
        {#if validation.valid}
          <span class="badge ok">Valid</span>
        {:else if validation.requiresProdConfirm}
          <span class="badge warn">Prod confirm required</span>
        {:else}
          <span class="badge err">{validation.conflicts.length > 0 ? 'Conflict' : 'Invalid'}</span>
        {/if}
      {/if}
    </div>
    <UiButton size="sm" icon="shield" loading={validating} disabled={tunnels.length === 0} onclick={onValidate}>
      {prod ? 'Validate (prod)…' : 'Validate tunnels'}
    </UiButton>
  </div>

  {#if tunnels.length === 0}
    <p class="form-hint rm-empty-hint">
      No loopback port forwards declared. Edit this devbox to add local-to-remote forwards.
    </p>
  {:else}
    <div class="tunnel-table-wrap">
      <table class="tunnel-table">
        <thead>
          <tr>
            <th>Name</th>
            <th>Local bind (loopback)</th>
            <th>Remote target</th>
            <th>Check</th>
          </tr>
        </thead>
        <tbody>
          {#each tunnels as t, idx (`${t.bindAddr}:${t.localPort}:${idx}`)}
            {@const loopOk = isLoopbackBind(t.bindAddr)}
            {@const portOk = t.localPort >= 1 && t.localPort <= 65535 && t.remotePort >= 1 && t.remotePort <= 65535}
            <tr>
              <td class="mono">{t.name || `tunnel-${idx + 1}`}</td>
              <td class="mono">{t.bindAddr || '127.0.0.1'}:{t.localPort}</td>
              <td class="mono">{t.remoteHost || '127.0.0.1'}:{t.remotePort}</td>
              <td>
                {#if !loopOk}
                  <span class="badge err">Non-loopback</span>
                {:else if !portOk}
                  <span class="badge err">Bad port</span>
                {:else}
                  <span class="badge ok">Loopback</span>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}

  {#if validation && (validation.errors.length > 0 || validation.warnings.length > 0)}
    <div class="rm-val-list">
      {#each validation.conflicts as conflict (conflict)}
        <div class="inline-banner err mono" role="alert">Conflict: {conflict}</div>
      {/each}
      {#each validation.errors.filter((e) => !validation.conflicts.includes(e)) as err (err)}
        <div class="inline-banner err mono" role="alert">{err}</div>
      {/each}
      {#each validation.warnings as warn (warn)}
        <div class="inline-banner warn mono">{warn}</div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .rm-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }
  .rm-count {
    font-size: 0.7857rem;
  }
  .rm-empty-hint {
    margin: 0;
  }
  .tunnel-table-wrap {
    overflow-x: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .tunnel-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .tunnel-table th,
  .tunnel-table td {
    text-align: left;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }
  .tunnel-table th {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    background: var(--bg-ctx);
  }
  .tunnel-table tbody tr:last-child td {
    border-bottom: none;
  }
  .rm-val-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
</style>
