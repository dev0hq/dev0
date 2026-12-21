<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';

  interface Props {
    output: string;
    lastExit: { exitCode: number; durationMs: number; command: string } | null;
    runnerWorkDir: string;
    onCopy: () => void;
    onClear: () => void;
  }

  let { output, lastExit, runnerWorkDir, onCopy, onClear }: Props = $props();
</script>

<div class="wb-pane flex-1">
  <div class="wb-pane-head">
    <div class="row-gap min-w-0">
      <span>Output</span>
      {#if lastExit}
        <UiStatusDot
          tone={lastExit.exitCode === 0 ? 'ok' : 'err'}
          label="exit {lastExit.exitCode} · {lastExit.durationMs} ms"
          mono
        />
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if runnerWorkDir !== '.'}
        <span class="mono muted cwd-label truncate" title={runnerWorkDir}>{runnerWorkDir}</span>
      {/if}
      <UiButton variant="ghost" size="sm" icon="copy" disabled={!output} onclick={onCopy}>Copy</UiButton>
      <UiButton variant="ghost" size="sm" disabled={!output && !lastExit} onclick={onClear}>Clear</UiButton>
    </div>
  </div>
  <pre class="term">{output || '(cleared)'}</pre>
</div>

<style>
  .cwd-label {
    font-size: 0.8571rem;
    max-width: 240px;
    font-weight: 400;
  }
  .term {
    margin: 0;
    padding: var(--panel-pad);
    flex: 1;
    min-height: 120px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    line-height: 1.55;
    white-space: pre-wrap;
    overflow: auto;
  }
</style>
