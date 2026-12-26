<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { MultipartFileSpec } from '../../modules/http/api';

  interface Props {
    files: MultipartFileSpec[];
    onChange: (next: MultipartFileSpec[]) => void;
    onError: (msg: string) => void;
  }

  const MAX_FILE_BYTES = 4 * 1024 * 1024;
  let { files, onChange, onError }: Props = $props();
  let fieldName = $state('file');
  let inputEl: HTMLInputElement | undefined = $state();

  function arrayBufferToBase64(buf: ArrayBuffer): string {
    const bytes = new Uint8Array(buf);
    let binary = '';
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
      binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    return btoa(binary);
  }

  async function onFilesPicked(e: Event) {
    const picked = Array.from((e.currentTarget as HTMLInputElement).files ?? []);
    if (picked.length === 0) return;
    const field = fieldName.trim() || 'file';
    const next = [...files];
    for (const f of picked) {
      if (f.size > MAX_FILE_BYTES) {
        onError(`"${f.name}" exceeds 4 MiB upload limit.`);
        continue;
      }
      const buf = await f.arrayBuffer();
      next.push({
        field,
        filename: f.name,
        contentType: f.type || 'application/octet-stream',
        contentBase64: arrayBufferToBase64(buf),
      });
    }
    onChange(next);
    if (inputEl) inputEl.value = '';
  }

  function removeAt(idx: number) {
    onChange(files.filter((_, i) => i !== idx));
  }

  function approxSize(b64: string): string {
    const bytes = Math.floor((b64.length * 3) / 4);
    return bytes >= 1024 ? `${(bytes / 1024).toFixed(1)} kB` : `${bytes} B`;
  }
</script>

<div class="mp-files">
  <div class="mp-head">
    <span class="muted mp-title">File attachments (max 4 MiB each)</span>
    <div class="mp-controls">
      <input
        class="ui-input mono mp-field"
        type="text"
        aria-label="Multipart file field name"
        placeholder="field"
        bind:value={fieldName}
      />
      <input bind:this={inputEl} type="file" multiple class="hidden-file" onchange={(e) => void onFilesPicked(e)} />
      <UiButton size="sm" icon="upload" onclick={() => inputEl?.click()}>Attach file</UiButton>
    </div>
  </div>
  {#if files.length > 0}
    <div class="mp-list">
      {#each files as f, i (`${f.field}-${f.filename}-${i}`)}
        <div class="mp-row mono">
          <span class="mp-fname truncate" title={f.filename}>{f.field}: {f.filename}</span>
          <span class="muted mp-meta">{approxSize(f.contentBase64)}</span>
          <UiButton
            variant="icon"
            size="sm"
            icon="close"
            ariaLabel={`Remove ${f.filename}`}
            onclick={() => removeAt(i)}
          />
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .mp-files {
    border-top: 1px solid var(--border);
    background: var(--bg);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .mp-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .mp-title {
    font-size: 0.7857rem;
    font-weight: 600;
  }
  .mp-controls {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .mp-field {
    width: 100px;
    height: var(--input-h-sm);
    font-size: 0.7857rem;
  }
  .hidden-file {
    display: none;
  }
  .mp-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .mp-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--bg-deep);
    font-size: 0.7857rem;
  }
  .mp-fname {
    flex: 1;
    min-width: 0;
  }
  .mp-meta {
    flex: none;
    font-size: 0.7143rem;
  }
</style>
