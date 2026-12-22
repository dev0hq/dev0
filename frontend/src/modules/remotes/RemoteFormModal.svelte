<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { DEVBOX_ID_RE, isLoopbackBind, SERVICE_NAME_RE, type Devbox, type TunnelSpec } from './api';

  interface Props {
    open: boolean;
    editing: Devbox | null;
    sshHosts: { id: string; label: string; host: string; port: number; username?: string }[];
    saving: boolean;
    onSave: (box: Devbox) => Promise<void>;
    onClose: () => void;
  }

  let { open, editing, sshHosts, saving, onSave, onClose }: Props = $props();

  const ENV_ITEMS: UiSelectItem[] = [
    { value: 'dev', label: 'Development (dev)' },
    { value: 'staging', label: 'Staging' },
    { value: 'prod', label: 'Prod (requires confirm)' },
    { value: 'production', label: 'Production (requires confirm)' },
  ];

  const SUPERVISOR_ITEMS: UiSelectItem[] = [
    { value: 'systemd', label: 'systemd (--user)' },
    { value: 'supervisord', label: 'supervisord' },
    { value: 'docker-compose', label: 'Docker Compose' },
    { value: 'pm2', label: 'PM2' },
  ];

  let id = $state('');
  let name = $state('');
  let host = $state('');
  let port = $state('22');
  let user = $state('dev');
  let env = $state('dev');
  let supervisor = $state('systemd');
  let sshHostId = $state('');
  let servicesText = $state('');
  let tunnels = $state<TunnelSpec[]>([]);
  let formError = $state('');

  const sshHostItems = $derived<UiSelectItem[]>([
    { value: '', label: 'None (manual / unset)' },
    ...sshHosts.map((h) => ({ value: h.id, label: `${h.label || h.id} (${h.host}:${h.port})` })),
  ]);

  $effect(() => {
    if (!open) return;
    formError = '';
    if (editing) {
      id = editing.id;
      name = editing.name;
      host = editing.host;
      port = String(editing.port || 22);
      user = editing.user;
      env = editing.env || 'dev';
      supervisor = editing.supervisor || 'systemd';
      sshHostId = editing.sshHostId ?? '';
      servicesText = (editing.services ?? []).join(', ');
      tunnels = structuredClone(editing.tunnels ?? []);
    } else {
      id = '';
      name = '';
      host = '';
      port = '22';
      user = 'dev';
      env = 'dev';
      supervisor = 'systemd';
      sshHostId = sshHosts[0]?.id ?? '';
      servicesText = '';
      tunnels = [];
    }
  });

  function slugId(raw: string): string {
    return raw
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 64);
  }

  function selectSshHost(nextId: string) {
    sshHostId = nextId;
    const found = sshHosts.find((h) => h.id === nextId);
    if (found) {
      host = found.host;
      port = String(found.port || 22);
      if (found.username) user = found.username;
    }
  }

  function addTunnel() {
    tunnels = [
      ...tunnels,
      { name: '', bindAddr: '127.0.0.1', localPort: 8080, remoteHost: '127.0.0.1', remotePort: 80 },
    ];
  }

  function removeTunnel(idx: number) {
    tunnels = tunnels.filter((_, i) => i !== idx);
  }

  function updateTunnel(idx: number, patch: Partial<TunnelSpec>) {
    tunnels = tunnels.map((t, i) => (i === idx ? { ...t, ...patch } : t));
  }

  async function submit(e: Event) {
    e.preventDefault();
    formError = '';
    const finalId = (editing ? editing.id : id.trim() || slugId(name)).trim();
    if (!DEVBOX_ID_RE.test(finalId)) {
      formError = 'ID must start with a letter or digit and use only letters, digits, ".", "_", or "-".';
      return;
    }
    if (!name.trim()) {
      formError = 'Display name is required.';
      return;
    }
    if (!host.trim()) {
      formError = 'Host is required.';
      return;
    }
    const parsedPort = Number(port.trim());
    if (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535) {
      formError = 'SSH port must be between 1 and 65535.';
      return;
    }
    if (!user.trim()) {
      formError = 'SSH user is required.';
      return;
    }
    const services = [
      ...new Set(
        servicesText
          .split(/[\n,]+/)
          .map((s) => s.trim())
          .filter(Boolean),
      ),
    ];
    for (const svc of services) {
      if (svc.includes('..') || !SERVICE_NAME_RE.test(svc)) {
        formError = `Invalid service unit name "${svc}".`;
        return;
      }
    }
    for (let i = 0; i < tunnels.length; i++) {
      const t = tunnels[i];
      if (!isLoopbackBind(t.bindAddr)) {
        formError = `Tunnel #${i + 1} bind address must be loopback-only (127.0.0.1, ::1, or localhost).`;
        return;
      }
      if (!Number.isInteger(t.localPort) || t.localPort < 1 || t.localPort > 65535) {
        formError = `Tunnel #${i + 1} local port must be between 1 and 65535.`;
        return;
      }
      if (!Number.isInteger(t.remotePort) || t.remotePort < 1 || t.remotePort > 65535) {
        formError = `Tunnel #${i + 1} remote port must be between 1 and 65535.`;
        return;
      }
    }
    await onSave({
      id: finalId,
      name: name.trim(),
      host: host.trim(),
      port: parsedPort,
      user: user.trim(),
      env,
      supervisor,
      sshHostId: sshHostId || undefined,
      services,
      tunnels: tunnels.map((t) => ({
        name: (t.name ?? '').trim() || undefined,
        bindAddr: (t.bindAddr ?? '').trim() || '127.0.0.1',
        localPort: Number(t.localPort),
        remoteHost: (t.remoteHost ?? '').trim() || '127.0.0.1',
        remotePort: Number(t.remotePort),
      })),
    });
  }
</script>

<UiDialog
  {open}
  title={editing ? `Edit devbox: ${editing.name}` : 'New remote devbox'}
  description="Credentials, passwords, and tokens are never stored here. Changing canonical fields invalidates SHA-256 trust."
  width="640px"
  level="modal"
  {onClose}
>
  <form class="rm-form" onsubmit={(e) => void submit(e)}>
    {#if formError}
      <div class="inline-banner err" role="alert">{formError}</div>
    {/if}

    <div class="form-grid-2">
      <UiFormField label="Display name" forId="rm-name">
        <input id="rm-name" class="ui-input" type="text" placeholder="API Staging Box" bind:value={name} />
      </UiFormField>
      <UiFormField
        label="Devbox ID"
        forId="rm-id"
        hint={editing ? 'Immutable after creation.' : 'Auto-derived if blank.'}
      >
        <input
          id="rm-id"
          class="ui-input mono"
          type="text"
          disabled={Boolean(editing)}
          placeholder={slugId(name) || 'api-staging'}
          bind:value={id}
        />
      </UiFormField>
    </div>

    <div class="form-grid-3">
      <UiFormField label="Host / IP" forId="rm-host">
        <input id="rm-host" class="ui-input mono" type="text" placeholder="box.example.internal" bind:value={host} />
      </UiFormField>
      <UiFormField label="SSH port" forId="rm-port">
        <input id="rm-port" class="ui-input mono" type="text" inputmode="numeric" bind:value={port} />
      </UiFormField>
      <UiFormField label="SSH user" forId="rm-user">
        <input id="rm-user" class="ui-input mono" type="text" placeholder="deploy" bind:value={user} />
      </UiFormField>
    </div>

    <div class="form-grid-2">
      <UiFormField label="Environment" forId="rm-env">
        <UiSelect id="rm-env" items={ENV_ITEMS} value={env} fullWidth onValueChange={(v) => (env = v)} />
      </UiFormField>
      <UiFormField label="Supervisor" forId="rm-sup">
        <UiSelect
          id="rm-sup"
          items={SUPERVISOR_ITEMS}
          value={supervisor}
          fullWidth
          onValueChange={(v) => (supervisor = v)}
        />
      </UiFormField>
    </div>

    <UiFormField
      label="Linked SSH host (canonical v4 identity)"
      forId="rm-ssh-host"
      hint="Canonical SSHHost reference. Host key fingerprint changes automatically invalidate SHA-256 trust."
    >
      <UiSelect id="rm-ssh-host" items={sshHostItems} value={sshHostId} fullWidth mono onValueChange={selectSshHost} />
    </UiFormField>

    <UiFormField
      label="Declared services (comma or newline separated)"
      forId="rm-services"
      hint="Pinned into the SHA-256 trust hash. Only declared units can be controlled or tailed."
    >
      <textarea
        id="rm-services"
        class="ui-textarea mono"
        rows="2"
        placeholder="nginx.service, php8.3-fpm.service"
        bind:value={servicesText}></textarea>
    </UiFormField>

    <div class="rm-tunnels-editor">
      <div class="rm-tunnels-head">
        <span class="form-label">Loopback tunnels ({tunnels.length})</span>
        <UiButton type="button" size="sm" icon="plus" onclick={addTunnel}>Add tunnel</UiButton>
      </div>
      {#if tunnels.length > 0}
        <div class="rm-tunnel-rows">
          {#each tunnels as t, idx (idx)}
            <div class="rm-tunnel-row">
              <input
                class="ui-input mono"
                type="text"
                placeholder="name"
                aria-label="Tunnel name"
                value={t.name ?? ''}
                oninput={(e) => updateTunnel(idx, { name: (e.currentTarget as HTMLInputElement).value })}
              />
              <input
                class="ui-input mono"
                class:invalid={!isLoopbackBind(t.bindAddr)}
                type="text"
                placeholder="127.0.0.1"
                aria-label="Local loopback bind"
                value={t.bindAddr ?? '127.0.0.1'}
                oninput={(e) => updateTunnel(idx, { bindAddr: (e.currentTarget as HTMLInputElement).value })}
              />
              <input
                class="ui-input mono"
                type="number"
                min="1"
                max="65535"
                placeholder="local"
                aria-label="Local port"
                value={t.localPort}
                oninput={(e) => updateTunnel(idx, { localPort: Number((e.currentTarget as HTMLInputElement).value) })}
              />
              <input
                class="ui-input mono"
                type="text"
                placeholder="127.0.0.1"
                aria-label="Remote host"
                value={t.remoteHost ?? '127.0.0.1'}
                oninput={(e) => updateTunnel(idx, { remoteHost: (e.currentTarget as HTMLInputElement).value })}
              />
              <input
                class="ui-input mono"
                type="number"
                min="1"
                max="65535"
                placeholder="remote"
                aria-label="Remote port"
                value={t.remotePort}
                oninput={(e) => updateTunnel(idx, { remotePort: Number((e.currentTarget as HTMLInputElement).value) })}
              />
              <UiButton
                type="button"
                variant="icon"
                size="sm"
                icon="trash"
                ariaLabel="Remove tunnel"
                className="danger"
                onclick={() => removeTunnel(idx)}
              />
            </div>
          {/each}
        </div>
        <span class="form-hint">Columns: name, local bind (loopback only), local port, remote host, remote port.</span>
      {/if}
    </div>

    <div class="form-actions">
      <UiButton type="button" onclick={onClose}>Cancel</UiButton>
      <UiButton type="submit" variant="primary" loading={saving}>{editing ? 'Save changes' : 'Create devbox'}</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .rm-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .rm-tunnels-editor {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rm-tunnels-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .rm-tunnel-rows {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .rm-tunnel-row {
    display: grid;
    grid-template-columns: minmax(70px, 1fr) minmax(90px, 1.1fr) 72px minmax(90px, 1.1fr) 72px auto;
    gap: 6px;
    align-items: center;
  }
  .rm-tunnel-row .invalid {
    border-color: var(--red);
  }
  @media (max-width: 640px) {
    .rm-tunnel-row {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
