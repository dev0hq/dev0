<script lang="ts">
  interface Props {
    railExpanded: boolean;
  }

  let { railExpanded }: Props = $props();
</script>

<div class="shell log-collapsed" class:rail-expanded={railExpanded} aria-busy="true" aria-label="Loading dev0">
  <div class="rail">
    {#each [1, 2, 3, 4, 5, 6] as n (n)}
      <div class="skel skel-rail"></div>
    {/each}
  </div>
  <main class="main">
    <div class="skel-page">
      <div class="page-head">
        <div class="skel-head-stack">
          <div class="skel skel-title"></div>
          <div class="skel skel-sub"></div>
        </div>
      </div>
      <div class="table-wrap skel-table">
        {#each [1, 2, 3, 4, 5] as n (n)}
          <div class="skel skel-row"></div>
        {/each}
      </div>
    </div>
  </main>
  <section class="log-drawer-skel">
    <div class="log-head-skel"><div class="skel skel-log-title"></div></div>
  </section>
</div>
<footer class="statusbar">
  <div class="skel skel-status-left"></div>
  <div class="skel skel-status-right"></div>
</footer>

<style>
  .shell {
    display: grid;
    grid-template-columns: var(--rail-w) minmax(0, 1fr);
    grid-template-rows: 1fr 40px;
    min-height: 0;
  }
  .shell.rail-expanded {
    grid-template-columns: var(--rail-w-expanded) minmax(0, 1fr);
  }
  .rail {
    grid-row: 1 / 3;
    background: var(--bg-deep);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    align-items: stretch;
    padding: 6px 0 0;
    gap: 2px;
    overflow: hidden;
  }
  .main {
    grid-row: 1 / 2;
    overflow: hidden;
    padding: 0;
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
  }
  .skel-rail {
    width: 36px;
    height: 36px;
    margin: 0 auto;
    border-radius: var(--radius-md);
  }
  .shell.rail-expanded .skel-rail {
    width: calc(100% - 24px);
    height: 32px;
  }
  .skel-page {
    padding: 18px 24px 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .skel-head-stack {
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 45%;
  }
  .skel-title {
    height: 26px;
    width: 140px;
  }
  .skel-sub {
    height: 14px;
    width: 100%;
  }
  .skel-table {
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .skel-row {
    height: 24px;
    width: 100%;
  }
  .skel-log-title {
    height: 12px;
    width: 110px;
  }
  .log-drawer-skel {
    grid-column: 2 / -1;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
  }
  .log-head-skel {
    min-height: 40px;
    display: flex;
    align-items: center;
    padding: 6px 14px;
    background: var(--bg-ctx);
  }
  .statusbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 0 14px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
  }
  .skel-status-left {
    height: 10px;
    width: 180px;
  }
  .skel-status-right {
    height: 10px;
    width: 120px;
  }
</style>
