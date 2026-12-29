<script lang="ts">
  import Icon from '../Icon.svelte';
  import { UiContextMenu, UiTooltip } from '../ui';
  import { coreApi } from '../../lib/coreApi';
  import type { RailCluster } from '../../lib/moduleRegistry';
  import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
  import { isPopoutModule } from '../../lib/window';
  import { buildRailCtxItems } from './shellHelpers';

  interface Props {
    groups: RailCluster[];
    bottom: ModuleSpec[];
    ctx: ShellContext;
    activeView: string;
    expanded: boolean;
    paletteShortcut?: string;
    onSelectView: (id: string) => void;
    onToggleExpanded: () => void;
  }

  let {
    groups,
    bottom,
    ctx,
    activeView,
    expanded,
    paletteShortcut = 'Ctrl+K',
    onSelectView,
    onToggleExpanded,
  }: Props = $props();

  const indexedGroups = $derived.by(() => {
    let offset = 0;
    return groups.map((group) => {
      const startIdx = offset;
      offset += group.modules.length;
      return { ...group, startIdx };
    });
  });

  function shortcutHint(shortcutIdx: number | null): string {
    if (shortcutIdx === null) return paletteShortcut;
    return shortcutIdx < 9 ? `Ctrl+${shortcutIdx + 1}` : paletteShortcut;
  }
</script>

{#snippet railButtonContent(
  mod: ModuleSpec,
  railBadge: { tone: 'ok' | 'warn' | 'err'; title?: string } | null,
  shortcutIdx: number | null,
)}
  {const CustomIcon = $derived(mod.iconComponent)}
  {const showAlertDot = $derived(Boolean(railBadge && railBadge.tone !== 'ok'))}
  {const showOverflowHint = $derived(expanded && shortcutIdx !== null && shortcutIdx >= 9)}
  {#if CustomIcon}
    <CustomIcon size={16} />
  {:else}
    <Icon name={mod.icon} size={16} />
  {/if}
  {#if expanded}
    <span class="rail-label">{mod.label}</span>
  {/if}
  {#if showAlertDot && railBadge}
    <span class="rail-dot {railBadge.tone}" aria-hidden="true"></span>
  {:else if showOverflowHint}
    <span class="rail-hint" aria-hidden="true">{paletteShortcut}</span>
  {/if}
{/snippet}

{#snippet railItem(mod: ModuleSpec, shortcutIdx: number | null)}
  {const rawBadge = $derived(mod.badge?.(ctx) ?? null)}
  {const railBadge = $derived(rawBadge && rawBadge.tone !== 'ok' ? rawBadge : null)}
  {const hint = $derived(shortcutHint(shortcutIdx))}
  {const tipParts = $derived(
    [
      `${mod.label} (${hint})`,
      coreApi.isDesktop() && isPopoutModule(mod.id) ? 'Right-click to pop out' : '',
      railBadge?.title ?? '',
    ].filter(Boolean),
  )}
  {const tipContent = $derived(tipParts.join(' — '))}
  {#if coreApi.isDesktop() && isPopoutModule(mod.id)}
    <UiContextMenu items={buildRailCtxItems(mod, onSelectView)}>
      <UiTooltip side="right" disabled={expanded && !railBadge?.title} content={tipContent}>
        {#snippet child({ props })}
          <button
            {...props}
            class={['rail-btn', { active: Boolean(activeView === mod.id) }]}
            type="button"
            aria-current={activeView === mod.id ? 'page' : undefined}
            aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
            onclick={() => onSelectView(mod.id)}
          >
            {@render railButtonContent(mod, railBadge, shortcutIdx)}
          </button>
        {/snippet}
      </UiTooltip>
    </UiContextMenu>
  {:else}
    <UiTooltip side="right" disabled={expanded && !railBadge?.title} content={tipContent}>
      {#snippet child({ props })}
        <button
          {...props}
          class={['rail-btn', { active: Boolean(activeView === mod.id) }]}
          type="button"
          aria-current={activeView === mod.id ? 'page' : undefined}
          aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
          onclick={() => onSelectView(mod.id)}
        >
          {@render railButtonContent(mod, railBadge, shortcutIdx)}
        </button>
      {/snippet}
    </UiTooltip>
  {/if}
{/snippet}

<nav class={['rail', { expanded: Boolean(expanded) }]} aria-label="Primary modules">
  {#each indexedGroups as group, groupIdx (group.id)}
    {#if expanded && group.label}
      <div class={['rail-group-head', { first: Boolean(groupIdx === 0) }]}>{group.label}</div>
    {:else if groupIdx > 0}
      <div class="rail-sep" role="separator"></div>
    {/if}
    {#each group.modules as mod, modIdx (mod.id)}
      {@render railItem(mod, group.startIdx + modIdx)}
    {/each}
  {/each}
  <div class="rail-spacer"></div>
  {#if bottom.length > 0}
    <div class="rail-sep rail-bottom-sep" role="separator"></div>
  {/if}
  {#each bottom as mod (mod.id)}
    {@render railItem(mod, null)}
  {/each}
  <UiTooltip side="right" disabled={expanded} content="Expand navigation">
    {#snippet child({ props })}
      <button
        {...props}
        class="rail-btn rail-toggle"
        type="button"
        aria-expanded={expanded}
        aria-label={expanded ? 'Collapse navigation rail' : 'Expand navigation rail'}
        onclick={onToggleExpanded}
      >
        <Icon name="panel-left" size={16} />
        {#if expanded}
          <span class="rail-label">Collapse</span>
        {/if}
      </button>
    {/snippet}
  </UiTooltip>
</nav>

<style>
  .rail {
    grid-row: 1 / 3;
    background: var(--bg-deep);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    align-items: stretch;
    padding: 4px 0 0;
    gap: 1px;
    overflow-y: auto;
    overflow-x: hidden;
  }
  .rail-group-head {
    padding: 10px 12px 3px;
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    font-weight: 600;
    line-height: 1.2;
    color: var(--muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    user-select: none;
    flex: none;
  }
  .rail-group-head.first {
    padding-top: 4px;
  }
  .rail-sep {
    height: 1px;
    margin: 4px 10px;
    background: var(--border);
    flex: none;
  }
  .rail.expanded .rail-bottom-sep {
    margin: 4px 12px;
  }
  .rail-btn {
    width: 100%;
    height: var(--rail-item-h, 38px);
    flex: none;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 0;
    color: var(--muted);
    position: relative;
    font-family: var(--font-ui);
    border-radius: 0;
  }
  .rail.expanded .rail-btn {
    justify-content: flex-start;
    padding: 0 12px;
  }
  .rail-btn:focus-visible {
    outline-offset: -2px;
  }
  .rail-label {
    font-size: 0.9286rem;
    font-weight: 400;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1;
    text-align: left;
  }
  .rail-hint {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    color: var(--muted);
    opacity: 0.75;
    flex: none;
  }
  .rail-dot {
    position: absolute;
    top: 8px;
    right: 10px;
    width: 6px;
    height: 6px;
    border-radius: var(--radius-full);
    pointer-events: none;
  }
  .rail.expanded .rail-dot {
    position: static;
    flex: none;
    margin-left: auto;
  }
  .rail-dot.warn {
    background: var(--accent);
  }
  .rail-dot.err {
    background: var(--red);
  }
  .rail-btn:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .rail-btn.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .rail-btn.active .rail-label {
    font-weight: 600;
  }
  .rail-btn.active::before {
    content: '';
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    width: var(--indicator-w);
    background: var(--accent);
    pointer-events: none;
  }
  .rail-toggle {
    margin-top: 2px;
    border-top: 1px solid var(--border);
  }
  .rail-spacer {
    flex: 1;
    min-height: 8px;
  }
</style>
