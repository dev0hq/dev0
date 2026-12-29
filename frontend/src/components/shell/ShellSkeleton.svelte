<script lang="ts">
  interface Props {
    railExpanded: boolean;
  }

  let { railExpanded }: Props = $props();
</script>

<div class={['shell', { 'rail-expanded': Boolean(railExpanded) }]} aria-busy="true" aria-label="Loading dev0">
  <div class="rail">
    {#each [1, 2, 3] as n (n)}
      <div class="skel skel-rail"></div>
    {/each}
    <div class="rail-sep"></div>
    {#each [4, 5, 6] as n (n)}
      <div class="skel skel-rail"></div>
    {/each}
    <div class="rail-sep"></div>
    {#each [7, 8, 9] as n (n)}
      <div class="skel skel-rail"></div>
    {/each}
  </div>
  <main class="main">
    <div class="wb-toolbar skel-toolbar">
      <div class="skel skel-title"></div>
      <div class="skel-actions">
        <div class="skel skel-btn"></div>
        <div class="skel skel-btn-primary"></div>
      </div>
    </div>
    <div class="skel-table">
      <div class="skel-thead">
        <div class="skel skel-th skel-w-lg"></div>
        <div class="skel skel-th skel-w-sm"></div>
        <div class="skel skel-th skel-w-md"></div>
      </div>
      {#each [1, 2, 3, 4, 5, 6] as n (n)}
        <div class="skel-tr">
          <div class="skel skel-cell skel-w-lg"></div>
          <div class="skel skel-cell skel-w-sm"></div>
          <div class="skel skel-cell skel-w-md"></div>
        </div>
      {/each}
    </div>
  </main>
</div>
<footer class="statusbar">
  <div class="skel skel-status-left"></div>
  <div class="skel skel-status-right"></div>
</footer>

<style>
  .shell {
    display: grid;
    grid-template-columns: var(--rail-w) minmax(0, 1fr);
    grid-template-rows: 1fr;
    min-height: 0;
  }
  .shell.rail-expanded {
    grid-template-columns: var(--rail-w-expanded) minmax(0, 1fr);
  }
  .rail {
    background: var(--bg-deep);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    align-items: stretch;
    padding: 8px 0 0;
    gap: 6px;
    overflow: hidden;
  }
  .rail-sep {
    height: 1px;
    margin: 4px 10px;
    background: var(--border);
    flex: none;
  }
  .main {
    overflow: hidden;
    padding: 0;
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    background: var(--bg);
  }
  .skel-rail {
    width: 24px;
    height: 24px;
    margin: 4px auto;
    border-radius: var(--radius-sm);
  }
  .shell.rail-expanded .skel-rail {
    width: calc(100% - 24px);
    height: 24px;
    margin: 4px 12px;
  }
  .skel-toolbar {
    justify-content: space-between;
  }
  .skel-title {
    height: 16px;
    width: 112px;
  }
  .skel-actions {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .skel-btn {
    height: 24px;
    width: 72px;
  }
  .skel-btn-primary {
    height: 24px;
    width: 84px;
  }
  .skel-table {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .skel-thead,
  .skel-tr {
    display: grid;
    grid-template-columns: minmax(140px, 2fr) minmax(80px, 1fr) minmax(100px, 1fr);
    align-items: center;
    gap: 16px;
    padding: 0 16px;
    border-bottom: 1px solid var(--border);
  }
  .skel-thead {
    height: 30px;
  }
  .skel-tr {
    height: 34px;
  }
  .skel-th {
    height: 10px;
  }
  .skel-cell {
    height: 12px;
  }
  .skel-w-lg {
    width: 58%;
  }
  .skel-w-md {
    width: 48%;
  }
  .skel-w-sm {
    width: 40%;
  }
  .statusbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    height: var(--statusbar-h, 26px);
    padding: 0 12px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
  }
  .skel-status-left {
    height: 10px;
    width: 160px;
  }
  .skel-status-right {
    height: 10px;
    width: 100px;
  }
</style>
