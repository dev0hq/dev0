<script lang="ts">
  import Icon from '../Icon.svelte';
  import { UiContextMenu, UiTooltip } from '../ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
  import { isPopoutModule } from '../../lib/window';
  import { buildRailCtxItems } from './shellHelpers';

  interface Props {
    top: ModuleSpec[];
    bottom: ModuleSpec[];
    ctx: ShellContext;
    activeView: string;
    expanded: boolean;
    onSelectView: (id: string) => void;
    onToggleExpanded: () => void;
  }

  let { top, bottom, ctx, activeView, expanded, onSelectView, onToggleExpanded }: Props = $props();
</script>

{#snippet railButtonContent(mod: ModuleSpec, railBadge: { tone: 'ok' | 'warn' | 'err'; title?: string } | null)}
  {@const CustomIcon = mod.iconComponent}
  {#if CustomIcon}
    <CustomIcon size={18} />
  {:else}
    <Icon name={mod.icon} size={18} />
  {/if}
  {#if expanded}
    <span class="rail-label">{mod.label}</span>
  {/if}
  {#if railBadge}
    <span class="rail-dot {railBadge.tone}" aria-hidden="true"></span>
  {/if}
{/snippet}

{#snippet railItem(mod: ModuleSpec, shortcutIdx: number | null)}
  {@const railBadge = mod.badge?.(ctx) ?? null}
  {@const tipContent = `${mod.label}${shortcutIdx !== null && shortcutIdx < 9 ? ` · Ctrl+${shortcutIdx + 1}` : ''}${coreApi.isDesktop() && isPopoutModule(mod.id) ? ' · Right-click to pop out' : ''}${railBadge?.title ? ` — ${railBadge.title}` : ''}`}
  {#if coreApi.isDesktop() && isPopoutModule(mod.id)}
    <UiContextMenu items={buildRailCtxItems(mod, onSelectView)}>
      <UiTooltip side="right" disabled={expanded && !railBadge?.title} content={tipContent}>
        {#snippet child({ props })}
          <button
            {...props}
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            aria-current={activeView === mod.id ? 'page' : undefined}
            aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
            onclick={() => onSelectView(mod.id)}
          >
            {@render railButtonContent(mod, railBadge)}
          </button>
        {/snippet}
      </UiTooltip>
    </UiContextMenu>
  {:else}
    <UiTooltip side="right" disabled={expanded && !railBadge?.title} content={tipContent}>
      {#snippet child({ props })}
        <button
          {...props}
          class="rail-btn"
          class:active={activeView === mod.id}
          type="button"
          aria-current={activeView === mod.id ? 'page' : undefined}
          aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
          onclick={() => onSelectView(mod.id)}
        >
          {@render railButtonContent(mod, railBadge)}
        </button>
      {/snippet}
    </UiTooltip>
  {/if}
{/snippet}

<nav class="rail" class:expanded aria-label="Primary modules">
  {#each top as mod, idx (mod.id)}
    {@render railItem(mod, idx)}
  {/each}
  <div class="rail-spacer"></div>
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
    padding: 6px 0 0;
    gap: 2px;
    overflow-y: auto;
    overflow-x: hidden;
  }
  .rail-btn {
    width: 100%;
    height: 40px;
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
    padding: 0 14px;
  }
  .rail-btn:focus-visible {
    outline-offset: -2px;
  }
  .rail-label {
    font-size: 0.9286rem;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1;
    text-align: left;
  }
  .rail-dot {
    position: absolute;
    top: 9px;
    right: 12px;
    width: 7px;
    height: 7px;
    border-radius: var(--radius-full);
    pointer-events: none;
  }
  .rail.expanded .rail-dot {
    position: static;
    flex: none;
    margin-left: auto;
  }
  .rail-dot.ok {
    background: var(--teal);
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
    margin-top: 4px;
    border-top: 1px solid var(--border);
  }
  .rail-spacer {
    flex: 1;
  }
</style>
