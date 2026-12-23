<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { redisApi, type RedisConnection } from '../../modules/redis/api';
  import { ENV_OPTIONS, MODE_OPTIONS, parseAddrList, TLS_OPTIONS } from './redisHelpers';

  interface Props {
    open: boolean;
    editingConn: RedisConnection | null;
    sshSelectItems: UiSelectItem[];
    folders?: Record<string, string>;
    onClose: () => void;
    onSaved: (saved: RedisConnection) => Promise<void>;
  }

  let { open, editingConn, sshSelectItems, folders = {}, onClose, onSaved }: Props = $props();

  let editingId = $state('');
  let label = $state('');
  let folder = $state('');
  let host = $state('127.0.0.1');
  let port = $state(6379);
  let username = $state('');
  let dbIndex = $state('0');
  let redisMode = $state<'standalone' | 'sentinel' | 'cluster'>('standalone');
  let masterName = $state('');
  let sentinelAddrsText = $state('');
  let clusterAddrsText = $state('');
  let sshHostId = $state('');
  let tlsMode = $state('');
  let env = $state<'local' | 'staging' | 'production'>('local');
  let readOnly = $state(false);
  let useResp3 = $state(false);
  let password = $state('');
  let formErr = $state('');
  let testing = $state(false);
  let testMsg = $state('');
  let testOk = $state(false);

  function resetForm() {
    editingId = '';
    label = '';
    folder = '';
    host = '127.0.0.1';
    port = 6379;
    username = '';
    dbIndex = '0';
    redisMode = 'standalone';
    masterName = '';
    sentinelAddrsText = '';
    clusterAddrsText = '';
    sshHostId = '';
    tlsMode = '';
    env = 'local';
    readOnly = false;
    useResp3 = false;
    password = '';
    formErr = '';
    testing = false;
    testMsg = '';
    testOk = false;
  }

  function hydrate(c: RedisConnection) {
    editingId = c.id;
    label = c.label;
    folder = folders[c.id] ?? '';
    host = c.host;
    port = c.port || 6379;
    username = c.username || '';
    redisMode = c.mode === 'sentinel' || c.mode === 'cluster' ? c.mode : 'standalone';
    dbIndex = redisMode === 'cluster' ? '0' : String(c.databaseIndex ?? 0);
    masterName = c.masterName || '';
    sentinelAddrsText = (c.sentinelAddrs ?? []).join('\n');
    clusterAddrsText = (c.clusterAddrs ?? []).join('\n');
    sshHostId = c.sshHostId || '';
    tlsMode = c.tlsMode || '';
    env = c.env === 'staging' || c.env === 'production' ? c.env : 'local';
    readOnly = c.env === 'production' ? true : c.readOnly;
    useResp3 = c.protocol === 3;
    password = '';
    formErr = '';
    testing = false;
    testMsg = '';
    testOk = false;
  }

  $effect(() => {
    if (!open) return;
    if (editingConn) {
      hydrate(editingConn);
    } else {
      resetForm();
    }
  });

  function closeDialog() {
    resetForm();
    onClose();
  }

  function buildDraftPayload(): RedisConnection | null {
    const sentinelAddrs = parseAddrList(sentinelAddrsText);
    const clusterAddrs = parseAddrList(clusterAddrsText);
    let cleanHost = host.trim();
    let p = Number(port);
    if (redisMode === 'standalone') {
      if (!cleanHost) return ((formErr = 'Enter a host for the Redis connection.'), null);
      if (!Number.isInteger(p) || p < 1 || p > 65535) return ((formErr = 'Enter a valid port (1–65535).'), null);
    } else if (redisMode === 'sentinel') {
      if (!masterName.trim()) return ((formErr = 'Sentinel mode requires a master name.'), null);
      if (sentinelAddrs.length === 0) return ((formErr = 'Enter at least one Sentinel address (host:port).'), null);
      if (!cleanHost) cleanHost = sentinelAddrs[0].split(':')[0] || '127.0.0.1';
      if (!Number.isInteger(p) || p < 1 || p > 65535) p = 26379;
    } else if (redisMode === 'cluster') {
      if (clusterAddrs.length === 0) return ((formErr = 'Enter at least one Cluster seed address (host:port).'), null);
      if (!cleanHost) cleanHost = clusterAddrs[0].split(':')[0] || '127.0.0.1';
      if (!Number.isInteger(p) || p < 1 || p > 65535) p = 6379;
    }
    const cleanDB = redisMode === 'cluster' ? '0' : dbIndex.trim() || '0';
    if (!/^\d+$/.test(cleanDB)) return ((formErr = 'Database index must be a non-negative integer.'), null);
    return {
      id: editingId || '',
      label: label.trim() || 'draft',
      host: cleanHost,
      port: p,
      username: username.trim(),
      databaseIndex: Number.parseInt(cleanDB, 10) || 0,
      secretRef: '',
      sshHostId,
      env,
      readOnly: env === 'production' ? true : readOnly,
      tlsMode: tlsMode || '',
      mode: redisMode,
      masterName: redisMode === 'sentinel' ? masterName.trim() : '',
      sentinelAddrs: redisMode === 'sentinel' ? sentinelAddrs : [],
      clusterAddrs: redisMode === 'cluster' ? clusterAddrs : [],
      protocol: useResp3 ? 3 : 2,
    };
  }

  async function testDraft() {
    formErr = '';
    testMsg = '';
    const payload = buildDraftPayload();
    if (!payload) return;
    testing = true;
    try {
      const raw = (await redisApi.redisTestConnectionDraft(payload, password)) as unknown as Record<string, unknown>;
      const ver = String(raw.serverVersion ?? raw.version ?? '');
      const topo = String(raw.topology ?? raw.mode ?? payload.mode ?? 'standalone');
      const lat = Number(raw.latencyMs ?? 0);
      const viaSsh = raw.viaSsh ? ' · SSH' : '';
      const tls = raw.tlsActive ? ' · TLS' : '';
      testOk = raw.ok !== false;
      testMsg = testOk
        ? `OK · ${lat} ms${ver ? ` · v${ver}` : ''} · ${topo}${viaSsh}${tls}`
        : String(raw.message ?? 'Connection check failed');
    } catch (err) {
      testOk = false;
      testMsg = String(err);
    } finally {
      testing = false;
    }
  }

  async function saveConn() {
    formErr = '';
    if (!label.trim()) return void (formErr = 'Enter a label for the Redis connection.');
    const payload = buildDraftPayload();
    if (!payload) return;
    const pw = password;
    const nextFolder = folder.trim();
    try {
      const saved = await redisApi.saveRedisConnection(payload, pw);
      if (saved?.id) await redisApi.setRedisConnectionFolder(saved.id, nextFolder).catch(() => undefined);
      resetForm();
      await onSaved(saved);
    } catch (err) {
      formErr = String(err);
    } finally {
      password = '';
    }
  }
</script>

<UiDialog
  {open}
  onClose={closeDialog}
  title={editingId ? 'Edit Redis connection' : 'New Redis connection'}
  width="500px"
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void saveConn();
    }}
  >
    <div class="form-grid-2">
      <UiFormField label="Label" forId="redis-label" required>
        <input id="redis-label" class="ui-input" placeholder="local-redis" bind:value={label} />
      </UiFormField>
      <UiFormField label="Folder / Group" forId="redis-folder">
        <input id="redis-folder" class="ui-input" placeholder="Core/Cache (optional)" bind:value={folder} />
      </UiFormField>
      <UiFormField label="Topology mode" forId="redis-mode">
        <UiSelect
          id="redis-mode"
          fullWidth
          ariaLabel="Redis topology mode"
          items={MODE_OPTIONS}
          value={redisMode}
          onValueChange={(v) => {
            redisMode = v as 'standalone' | 'sentinel' | 'cluster';
            if (redisMode === 'cluster') dbIndex = '0';
          }}
        />
      </UiFormField>
      {#if redisMode === 'standalone'}
        <UiFormField label="Host" forId="redis-host" required>
          <input id="redis-host" class="ui-input mono" placeholder="127.0.0.1" bind:value={host} />
        </UiFormField>
        <UiFormField label="Port" forId="redis-port" required>
          <input id="redis-port" class="ui-input mono" type="number" min="1" max="65535" bind:value={port} />
        </UiFormField>
      {:else if redisMode === 'sentinel'}
        <UiFormField label="Master name" forId="redis-master" required>
          <input id="redis-master" class="ui-input mono" placeholder="mymaster" bind:value={masterName} />
        </UiFormField>
        <div class="span-2">
          <UiFormField label="Sentinel addresses (host:port, comma or newline)" forId="redis-sentinels" required>
            <textarea
              id="redis-sentinels"
              class="ui-textarea mono"
              rows="2"
              placeholder="127.0.0.1:26379&#10;127.0.0.1:26380"
              bind:value={sentinelAddrsText}></textarea>
          </UiFormField>
        </div>
      {:else}
        <div class="span-2">
          <UiFormField label="Cluster seed addresses (host:port, comma or newline)" forId="redis-clusters" required>
            <textarea
              id="redis-clusters"
              class="ui-textarea mono"
              rows="2"
              placeholder="127.0.0.1:7000&#10;127.0.0.1:7001"
              bind:value={clusterAddrsText}></textarea>
          </UiFormField>
        </div>
      {/if}
      <UiFormField label={redisMode === 'cluster' ? 'DB index (fixed 0)' : 'DB index'} forId="redis-db">
        <input
          id="redis-db"
          class="ui-input mono"
          inputmode="numeric"
          placeholder="0"
          disabled={redisMode === 'cluster'}
          bind:value={dbIndex}
        />
      </UiFormField>
      <UiFormField label="Username (ACL, optional)" forId="redis-user">
        <input id="redis-user" class="ui-input mono" placeholder="default" bind:value={username} />
      </UiFormField>
      <UiFormField label="Password (Keyring)" forId="redis-pass">
        <input
          id="redis-pass"
          class="ui-input"
          type="password"
          autocomplete="new-password"
          placeholder={editingId ? 'Leave blank to keep saved' : 'Optional'}
          bind:value={password}
        />
      </UiFormField>
      <UiFormField label="Environment" forId="redis-env">
        <UiSelect
          id="redis-env"
          fullWidth
          ariaLabel="Environment"
          items={ENV_OPTIONS}
          value={env}
          onValueChange={(v) => {
            env = v as 'local' | 'staging' | 'production';
            if (env === 'production') readOnly = true;
          }}
        />
      </UiFormField>
      <UiFormField label="SSH tunnel" forId="redis-ssh">
        <UiSelect
          id="redis-ssh"
          fullWidth
          ariaLabel="SSH tunnel"
          items={sshSelectItems}
          value={sshHostId}
          onValueChange={(v) => (sshHostId = v)}
        />
      </UiFormField>
      <UiFormField label="TLS mode" forId="redis-tls">
        <UiSelect
          id="redis-tls"
          fullWidth
          mono
          ariaLabel="TLS mode"
          items={TLS_OPTIONS}
          value={tlsMode}
          onValueChange={(v) => (tlsMode = v)}
        />
      </UiFormField>
      {#if sshHostId}
        <div class="span-2"><span class="badge ok">Via SSH tunnel</span></div>
      {/if}
      {#if tlsMode === 'disable'}
        <div class="field-error span-2">Warning: TLS disabled. Credentials and values travel in plaintext.</div>
      {/if}
      <div class="chk-wrap span-2">
        <label class="chk">
          <input
            type="checkbox"
            checked={env === 'production' ? true : readOnly}
            disabled={env === 'production'}
            onchange={(e) => (readOnly = (e.currentTarget as HTMLInputElement).checked)}
          />
          <span>Read-only</span>
        </label>
        <label class="chk">
          <input type="checkbox" bind:checked={useResp3} />
          <span>RESP3 protocol</span>
        </label>
        {#if env === 'production'}
          <span class="form-hint">Locked for production</span>
        {/if}
      </div>
    </div>

    {#if testMsg}
      <div class="inline-banner {testOk ? 'ok' : 'err'}" role="status">{testMsg}</div>
    {/if}

    {#if formErr}
      <div class="field-error" role="alert">{formErr}</div>
    {/if}

    <div class="form-actions">
      <UiButton icon="plug" loading={testing} disabled={testing} onclick={() => void testDraft()}>
        Test connection
      </UiButton>
      <span class="flex-1"></span>
      <UiButton onclick={closeDialog}>Cancel</UiButton>
      <UiButton variant="primary" type="submit">{editingId ? 'Update connection' : 'Save connection'}</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .span-2 {
    grid-column: 1 / -1;
  }
  .chk-wrap {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.9286rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .chk input {
    margin: 0;
  }
</style>
