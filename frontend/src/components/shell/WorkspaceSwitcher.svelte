<script lang="ts">
  import { onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import Icon from '../Icon.svelte';
  import { UiDropdownMenu, type UiMenuItem } from '../ui';
  import type { Site } from '../../lib/types';
  import { workspacesApi, type WorkspaceActionResult } from '../../modules/workspaces/api';

  interface Props {
    compact?: boolean;
    align?: 'start' | 'center' | 'end';
    sites?: Site[];
    onSwitched?: (res: WorkspaceActionResult) => void;
    onError?: (msg: string) => void;
    onOpenWorkspaces?: () => void;
  }

  let { compact = false, align = 'end', sites, onSwitched, onError, onOpenWorkspaces }: Props = $props();

  let loadedSites = $state.raw<Site[]>([]);
  let activeDir = $state('');
  let loading = $state(false);
  let switching = $state(false);
  let loadErr = $state('');

  const availableSites = $derived(sites ?? loadedSites);

  const activeLabel = $derived.by(() => {
    if (!activeDir) return compact ? 'Workspace' : 'Switch workspace';
    const match = availableSites.find((s) => s.path.toLowerCase() === activeDir.toLowerCase());
    if (match?.domain) return match.domain;
    return activeDir.split(/[\\/]/).filter(Boolean).pop() ?? 'Workspace';
  });

  async function refresh() {
    loading = true;
    loadErr = '';
    try {
      const [active, list] = await Promise.all([
        workspacesApi.activeWorkspace().catch(() => ''),
        sites !== undefined ? Promise.resolve(sites) : workspacesApi.listLocalSites(),
      ]);
      activeDir = typeof active === 'string' ? active : '';
      if (sites === undefined) loadedSites = Array.isArray(list) ? list : [];
    } catch (err) {
      loadErr = String(err);
    } finally {
      loading = false;
    }
  }

  async function switchTo(site: Site) {
    if (switching) return;
    switching = true;
    try {
      const res = await workspacesApi.workspaceSwitch(site.path);
      activeDir = res.path || site.path;
      onSwitched?.(res);
    } catch (err) {
      onError?.(String(err));
    } finally {
      switching = false;
    }
  }

  async function stopActive() {
    if (switching || !activeDir) return;
    switching = true;
    try {
      const res = await workspacesApi.workspaceDown(activeDir);
      activeDir = '';
      onSwitched?.(res);
    } catch (err) {
      onError?.(String(err));
    } finally {
      switching = false;
    }
  }

  const menuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [];
    if (loading && availableSites.length === 0) {
      items.push({ id: '__loading', label: 'Loading sites…', disabled: true, onSelect: () => {} });
    } else if (loadErr && availableSites.length === 0) {
      items.push({ id: '__err', label: 'Could not load sites', disabled: true, onSelect: () => {} });
      items.push({ id: '__retry', label: 'Retry loading sites', icon: 'refresh', onSelect: () => void refresh() });
    } else if (availableSites.length === 0) {
      items.push({ id: '__empty', label: 'No local sites found', disabled: true, onSelect: () => {} });
    } else {
      for (const site of availableSites.slice(0, 12)) {
        const isCurrent = Boolean(activeDir && activeDir.toLowerCase() === site.path.toLowerCase());
        items.push({
          id: `ws:${site.path}`,
          label: site.domain || site.name,
          icon: isCurrent ? 'check-circle' : 'layers',
          disabled: switching,
          onSelect: () => void switchTo(site),
        });
      }
    }

    if (activeDir || onOpenWorkspaces) {
      items.push({ kind: 'separator', id: '__sep' });
    }
    if (activeDir) {
      items.push({
        id: '__down',
        label: 'Stop active workspace',
        icon: 'stop',
        disabled: switching,
        onSelect: () => void stopActive(),
      });
    }
    if (onOpenWorkspaces) {
      items.push({
        id: '__open',
        label: 'Manage workspaces…',
        icon: 'folder',
        onSelect: () => onOpenWorkspaces(),
      });
    }
    return items;
  });

  onMount(() => {
    void refresh();
    const offOverlay = Events.On('workspace:overlay-changed', () => void refresh());
    const offRefresh = Events.On('shell:refresh', () => void refresh());
    return () => {
      offOverlay?.();
      offRefresh?.();
    };
  });
</script>

<div class={['ws-switcher', { compact: Boolean(compact) }]}>
  <UiDropdownMenu
    {align}
    items={menuItems}
    triggerClass="ws-pill"
    ariaLabel="Switch active workspace"
    title={activeDir || 'Switch active workspace'}
  >
    {#snippet trigger({ props })}
      <button
        {...props}
        type="button"
        class={['ws-pill', { active: Boolean(activeDir), busy: Boolean(switching) }]}
        aria-label="Switch active workspace"
        title={activeDir || 'Switch active workspace'}
      >
        <span class={['ws-dot', { on: Boolean(activeDir) }]} aria-hidden="true"></span>
        <span class="ws-pill-label">{switching ? 'Switching…' : activeLabel}</span>
        <Icon name="chevron-down" size={11} />
      </button>
    {/snippet}
  </UiDropdownMenu>
</div>

<style>
  .ws-switcher {
    --wails-draggable: no-drag;
    display: inline-flex;
    align-items: center;
    min-width: 0;
  }
  .ws-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 26px;
    max-width: 170px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid transparent;
    background: transparent;
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    font-weight: 400;
    cursor: pointer;
    min-width: 0;
  }
  .ws-switcher.compact .ws-pill {
    max-width: 148px;
  }
  .ws-pill:hover,
  .ws-pill:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }
  .ws-pill.active {
    color: var(--text);
  }
  .ws-pill.busy {
    opacity: 0.7;
  }
  .ws-pill-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .ws-dot {
    width: 6px;
    height: 6px;
    border-radius: var(--radius-full);
    background: var(--muted);
    opacity: 0.5;
    flex: none;
  }
  .ws-dot.on {
    background: var(--teal);
    opacity: 1;
  }
</style>
