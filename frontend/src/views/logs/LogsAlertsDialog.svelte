<script lang="ts">
  import { UiButton, UiDialog, UiSelect } from '../../components/ui';
  import { logsApi, type LogAlertRule, type LogWatchItem } from '../../modules/logs/api';

  interface Props {
    open: boolean;
    selectedFiles: string[];
    selectedParser: string;
    onClose: () => void;
    onRestoreWatchPaths?: (paths: string[]) => void;
  }

  let { open, selectedFiles, selectedParser, onClose, onRestoreWatchPaths }: Props = $props();

  let rules = $state<LogAlertRule[]>([]);
  let watchItems = $state<LogWatchItem[]>([]);
  let workspaceKey = $state('default');
  let name = $state('');
  let pattern = $state('');
  let source = $state('all');
  let minLevel = $state('warn');
  let cooldownSec = $state(60);
  let busy = $state(false);
  let statusMsg = $state('');
  let errMsg = $state('');

  const LEVEL_OPTS = [
    { value: 'info', label: 'info+' },
    { value: 'warn', label: 'warn+' },
    { value: 'err', label: 'err' },
  ];

  async function loadAll() {
    busy = true;
    errMsg = '';
    try {
      const [r, w] = await Promise.all([
        logsApi.listLogAlertRules(),
        logsApi.listLogWatchSet(workspaceKey.trim() || 'default'),
      ]);
      rules = r;
      watchItems = w;
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function addRule() {
    if (!name.trim() || !pattern.trim()) return;
    busy = true;
    errMsg = '';
    statusMsg = '';
    try {
      await logsApi.saveLogAlertRule({
        id: '',
        name: name.trim(),
        source: source.trim() || 'all',
        minLevel,
        pattern: pattern.trim(),
        enabled: true,
        cooldownSec: Math.max(5, Number(cooldownSec) || 60),
      });
      name = '';
      pattern = '';
      statusMsg = 'Saved alert rule.';
      await loadAll();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function deleteRule(id: string) {
    busy = true;
    errMsg = '';
    try {
      await logsApi.deleteLogAlertRule(id);
      rules = rules.filter((r) => r.id !== id);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function saveWatchSet() {
    busy = true;
    errMsg = '';
    statusMsg = '';
    const ws = workspaceKey.trim() || 'default';
    try {
      await logsApi.saveLogWatchSet(
        ws,
        selectedFiles.map((path) => ({ workspaceKey: ws, path, parser: selectedParser || 'auto' })),
      );
      statusMsg = `Saved ${selectedFiles.length} file(s) to watch set "${ws}".`;
      await loadAll();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  $effect(() => {
    if (open) void loadAll();
  });
</script>

<UiDialog {open} {onClose} ariaLabel="Log alerts and watch sets" width="560px" padding="0">
  <div class="dlg-head">
    <strong>Log alerts &amp; watch sets</strong>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close alerts dialog" onclick={onClose} />
  </div>
  <div class="dlg-body">
    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}
    {#if statusMsg}
      <div class="status-note mono">{statusMsg}</div>
    {/if}

    <section class="sec">
      <h4 class="sec-title">Regex alert rules</h4>
      <form
        class="rule-form"
        onsubmit={(e) => {
          e.preventDefault();
          void addRule();
        }}
      >
        <input class="ui-input" placeholder="Rule name" aria-label="Alert rule name" bind:value={name} />
        <input
          class="ui-input mono"
          placeholder="Regex pattern (e.g. deadlock|FATAL)"
          aria-label="Alert regex"
          bind:value={pattern}
        />
        <div class="row-gap-sm">
          <input
            class="ui-input mono src-in"
            placeholder="source (all)"
            aria-label="Source filter"
            bind:value={source}
          />
          <UiSelect
            compact
            items={LEVEL_OPTS}
            value={minLevel}
            ariaLabel="Minimum level"
            onValueChange={(v) => (minLevel = v)}
          />
          <input
            class="ui-input mono cd-in"
            type="number"
            min="5"
            aria-label="Cooldown seconds"
            bind:value={cooldownSec}
          />
          <UiButton size="sm" variant="primary" type="submit" disabled={busy || !name.trim() || !pattern.trim()}>
            Add
          </UiButton>
        </div>
      </form>
      {#if rules.length === 0}
        <p class="muted small-txt">No saved alert rules yet.</p>
      {:else}
        <div class="item-list">
          {#each rules as r (r.id)}
            <div class="item-row">
              <div class="min-w-0">
                <div class="item-name">{r.name}</div>
                <div class="mono muted small-txt">{r.source} · {r.minLevel}+ · /{r.pattern}/i · {r.cooldownSec}s</div>
              </div>
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                ariaLabel={`Delete ${r.name}`}
                onclick={() => void deleteRule(r.id)}
              />
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section class="sec">
      <h4 class="sec-title">Workspace tail watch set</h4>
      <div class="row-gap-sm">
        <input class="ui-input mono" bind:value={workspaceKey} placeholder="Workspace key" aria-label="Workspace key" />
        <UiButton size="sm" onclick={() => void loadAll()} disabled={busy}>Load</UiButton>
        <UiButton
          size="sm"
          variant="primary"
          onclick={() => void saveWatchSet()}
          disabled={busy || selectedFiles.length === 0}
        >
          Save selected ({selectedFiles.length})
        </UiButton>
      </div>
      {#if watchItems.length > 0}
        <div class="item-list">
          {#each watchItems as w (w.path)}
            <div class="item-row">
              <span class="mono small-txt truncate" title={w.path}>{w.path} ({w.parser})</span>
            </div>
          {/each}
        </div>
        {#if onRestoreWatchPaths}
          <UiButton size="sm" variant="ghost" onclick={() => onRestoreWatchPaths?.(watchItems.map((w) => w.path))}>
            Restore watch set
          </UiButton>
        {/if}
      {:else}
        <p class="muted small-txt">No persisted watch paths for "{workspaceKey}".</p>
      {/if}
    </section>
  </div>
</UiDialog>

<style>
  .dlg-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .dlg-body {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px;
    max-height: 75vh;
    overflow-y: auto;
  }
  .sec {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .sec-title {
    margin: 0;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
  }
  .rule-form {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .src-in {
    width: 120px;
  }
  .cd-in {
    width: 68px;
  }
  .item-list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .item-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }
  .item-row:last-child {
    border-bottom: none;
  }
  .item-name {
    font-size: 0.8571rem;
    font-weight: 500;
  }
  .small-txt {
    font-size: 0.7857rem;
  }
  .status-note {
    font-size: 0.7857rem;
    color: var(--teal);
  }
</style>
