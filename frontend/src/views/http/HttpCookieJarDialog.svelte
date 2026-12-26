<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState } from '../../components/ui';
  import { httpApi, type HTTPCookieRecord } from '../../modules/http/api';

  interface Props {
    open: boolean;
    scope: string;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, scope, onClose, onLog }: Props = $props();

  let cookies = $state.raw<HTTPCookieRecord[]>([]);
  let busy = $state(false);
  let errMsg = $state('');
  let domain = $state('');
  let path = $state('/');
  let name = $state('');
  let value = $state('');
  let httpOnly = $state(false);
  let prevOpen = false;

  const effectiveScope = $derived(scope.trim() || 'default');

  $effect(() => {
    if (open && !prevOpen) {
      void refresh();
    }
    prevOpen = open;
  });

  async function refresh() {
    busy = true;
    errMsg = '';
    try {
      cookies = await httpApi.listHTTPCookies(effectiveScope);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function addCookie() {
    if (!domain.trim() || !name.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.saveHTTPCookie(effectiveScope, {
        domain: domain.trim(),
        path: path.trim() || '/',
        name: name.trim(),
        value,
        httpOnly,
      });
      name = '';
      value = '';
      httpOnly = false;
      onLog('http', 'ok', `Saved cookie in scope "${effectiveScope}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function deleteCookie(id: string) {
    busy = true;
    errMsg = '';
    try {
      await httpApi.deleteHTTPCookie(id);
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function clearScope() {
    busy = true;
    errMsg = '';
    try {
      await httpApi.clearHTTPCookies(effectiveScope);
      cookies = [];
      onLog('http', 'ok', `Cleared cookies for "${effectiveScope}"`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog {open} {onClose} title={`Cookie Jar (${effectiveScope})`} width="680px">
  <div class="ck-stack">
    <div class="muted ck-note">Sensitive, auth, token, CSRF, and HttpOnly cookies are stored in the OS keyring.</div>

    <div class="ck-form">
      <input class="ui-input mono" placeholder="app.test" aria-label="Cookie domain" bind:value={domain} />
      <input class="ui-input mono ck-path" placeholder="/" aria-label="Cookie path" bind:value={path} />
      <input class="ui-input mono" placeholder="name" aria-label="Cookie name" bind:value={name} />
      <input class="ui-input mono" type="password" placeholder="value" aria-label="Cookie value" bind:value={value} />
      <label class="ck-chk">
        <input type="checkbox" bind:checked={httpOnly} />
        <span>HttpOnly</span>
      </label>
      <UiButton size="sm" variant="primary" disabled={busy || !domain.trim() || !name.trim()} onclick={addCookie}>
        Save
      </UiButton>
    </div>

    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}

    {#if cookies.length === 0}
      <UiEmptyState
        centered
        icon="key"
        title="No cookies saved"
        description="Cookies from responses or manual entries appear here."
      />
    {:else}
      <div class="ck-list">
        {#each cookies as c (c.id)}
          <div class="ck-row mono">
            <span class="ck-name truncate">{c.name}</span>
            <span class="muted truncate">{c.domain}{c.path}</span>
            <span class="ck-val truncate">
              {#if c.isSensitive || c.httpOnly}
                <span class="badge warn">Keyring</span>
              {:else}
                {c.value}
              {/if}
            </span>
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              ariaLabel={`Delete cookie ${c.name}`}
              onclick={() => void deleteCookie(c.id)}
            />
          </div>
        {/each}
      </div>
    {/if}

    <div class="ck-actions">
      <UiButton size="sm" variant="ghost" disabled={busy || cookies.length === 0} onclick={clearScope}>
        Clear scope
      </UiButton>
      <UiButton size="sm" onclick={onClose}>Close</UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .ck-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ck-note {
    font-size: 0.7857rem;
  }
  .ck-form {
    display: grid;
    grid-template-columns: 1fr 64px 1fr 1fr auto auto;
    gap: 6px;
    align-items: center;
  }
  .ck-path {
    text-align: center;
  }
  .ck-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .ck-list {
    max-height: 280px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }
  .ck-row {
    display: grid;
    grid-template-columns: 140px 1fr 120px auto;
    gap: 8px;
    align-items: center;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .ck-row:last-child {
    border-bottom: none;
  }
  .ck-name {
    font-weight: 600;
  }
  .ck-actions {
    display: flex;
    justify-content: space-between;
    gap: 8px;
  }
</style>
