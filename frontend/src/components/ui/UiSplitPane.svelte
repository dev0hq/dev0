<script lang="ts">
  import type { Snippet } from 'svelte';
  import { loadPref, savePref } from '../../lib/ui';

  interface Props {
    direction?: 'horizontal' | 'vertical';
    storageKey?: string;
    defaultSize?: number;
    minFirst?: number;
    maxFirst?: number;
    minSecond?: number;
    ariaLabel?: string;
    className?: string;
    first: Snippet;
    second: Snippet;
  }

  let {
    direction = 'horizontal',
    storageKey,
    defaultSize = 260,
    minFirst = 160,
    maxFirst = 560,
    minSecond = 200,
    ariaLabel = 'Resize panes',
    className = '',
    first,
    second,
  }: Props = $props();

  function clamp(val: number, total?: number): number {
    const capByTotal = total && total > 0 ? Math.max(minFirst, total - minSecond) : maxFirst;
    return Math.round(Math.max(minFirst, Math.min(Math.min(maxFirst, capByTotal), val)));
  }

  let containerEl = $state<HTMLDivElement | null>(null);
  let customSize = $state<number | null>(null);
  let dragging = $state(false);
  let initialized = false;

  const size = $derived(customSize ?? clamp(defaultSize));

  $effect(() => {
    if (!initialized) {
      initialized = true;
      if (storageKey) {
        const raw = Number(loadPref(storageKey, ''));
        if (Number.isFinite(raw) && raw > 0) {
          customSize = clamp(raw);
        }
      }
    }
  });

  function onPointerDown(e: PointerEvent) {
    if (!containerEl) return;
    e.preventDefault();
    dragging = true;
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    const rect = containerEl.getBoundingClientRect();

    function onMove(ev: PointerEvent) {
      customSize =
        direction === 'horizontal'
          ? clamp(ev.clientX - rect.left, rect.width)
          : clamp(ev.clientY - rect.top, rect.height);
    }

    function onUp() {
      dragging = false;
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.removeEventListener('pointercancel', onUp);
      if (storageKey) savePref(storageKey, String(size));
    }

    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
    target.addEventListener('pointercancel', onUp);
  }

  function onKeyDown(e: KeyboardEvent) {
    const step = e.shiftKey ? 24 : 8;
    const decKey = direction === 'horizontal' ? 'ArrowLeft' : 'ArrowUp';
    const incKey = direction === 'horizontal' ? 'ArrowRight' : 'ArrowDown';
    if (e.key !== decKey && e.key !== incKey && e.key !== 'Home') return;
    e.preventDefault();
    const total = containerEl
      ? direction === 'horizontal'
        ? containerEl.clientWidth
        : containerEl.clientHeight
      : undefined;
    if (e.key === 'Home') {
      customSize = clamp(defaultSize, total);
    } else if (e.key === decKey) {
      customSize = clamp(size - step, total);
    } else {
      customSize = clamp(size + step, total);
    }
    if (storageKey) savePref(storageKey, String(size));
  }

  function resetSize() {
    customSize = clamp(defaultSize);
    if (storageKey) savePref(storageKey, String(size));
  }
</script>

<div
  bind:this={containerEl}
  class={[`ui-split ${direction} ${className}`, { dragging: Boolean(dragging) }]}
  style:grid-template-columns={direction === 'horizontal' ? `${size}px 1px minmax(0, 1fr)` : undefined}
  style:grid-template-rows={direction === 'vertical' ? `${size}px 1px minmax(0, 1fr)` : undefined}
>
  <div class="ui-split-pane first">
    {@render first()}
  </div>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <div
    class="ui-split-handle"
    role="separator"
    tabindex="0"
    aria-label={ariaLabel}
    aria-orientation={direction === 'horizontal' ? 'vertical' : 'horizontal'}
    aria-valuemin={minFirst}
    aria-valuemax={maxFirst}
    aria-valuenow={size}
    onpointerdown={onPointerDown}
    onkeydown={onKeyDown}
    ondblclick={resetSize}
  ></div>
  <div class="ui-split-pane second">
    {@render second()}
  </div>
</div>

<style>
  .ui-split {
    display: grid;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .ui-split.dragging {
    user-select: none;
  }
  .ui-split-pane {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .ui-split-handle {
    position: relative;
    background: var(--border);
    z-index: var(--z-sticky);
    touch-action: none;
  }
  .ui-split-handle::after {
    content: '';
    position: absolute;
  }
  .ui-split.horizontal > .ui-split-handle {
    cursor: col-resize;
  }
  .ui-split.horizontal > .ui-split-handle::after {
    inset: 0 -3px;
  }
  .ui-split.vertical > .ui-split-handle {
    cursor: row-resize;
  }
  .ui-split.vertical > .ui-split-handle::after {
    inset: -3px 0;
  }
  .ui-split-handle:hover,
  .ui-split-handle:focus-visible,
  .ui-split.dragging > .ui-split-handle {
    background: var(--accent);
  }
  .ui-split-handle:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
</style>
