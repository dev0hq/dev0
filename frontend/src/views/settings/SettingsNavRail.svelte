<script lang="ts">
  import type { SettingsTab } from './settingsHelpers';

  interface TabEntry {
    id: SettingsTab;
    label: string;
  }

  interface Props {
    tab: SettingsTab;
    railSearch: string;
    visibleTabs: readonly TabEntry[];
    onSelectTab: (next: SettingsTab) => void;
    onTabKeydown: (e: KeyboardEvent, idx: number) => void;
  }

  let { tab, railSearch = $bindable(), visibleTabs, onSelectTab, onTabKeydown }: Props = $props();
</script>

<nav class="settings-rail" aria-label="Settings sections">
  <div class="settings-rail-search">
    <input
      class="ui-input"
      type="search"
      aria-label="Filter settings sections"
      placeholder="Filter sections…"
      bind:value={railSearch}
    />
  </div>
  {#if visibleTabs.length === 0}
    <div class="settings-rail-empty">No matching section.</div>
  {:else}
    <div class="stab-rail" role="tablist" aria-label="Settings sections">
      {#each visibleTabs as st, idx (st.id)}
        <button
          id="stab-{st.id}"
          class={['stab', { 'sel-row': Boolean(tab === st.id) }]}
          type="button"
          role="tab"
          tabindex={tab === st.id ? 0 : -1}
          aria-selected={tab === st.id}
          onclick={() => onSelectTab(st.id)}
          onkeydown={(e) => onTabKeydown(e, idx)}
        >
          {st.label}
        </button>
      {/each}
    </div>
  {/if}
</nav>
