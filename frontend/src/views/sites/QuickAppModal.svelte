<script lang="ts">
  import type { EditorInfo, PHPVersion } from '../../lib/types';

  interface Props {
    open: boolean;
    qaName: string;
    qaTemplate: string;
    qaPHP: string;
    qaEditor: string;
    qaTLS: boolean;
    qaCreateDB: boolean;
    qaDBEngine: string;
    qaBusy: boolean;
    phpVersions: PHPVersion[];
    foundEditors: EditorInfo[];
    onClose: () => void;
    onSubmit: () => void;
    onNameChange: (v: string) => void;
    onTemplateChange: (v: string) => void;
    onPHPChange: (v: string) => void;
    onEditorChange: (v: string) => void;
    onTLSChange: (v: boolean) => void;
    onCreateDBChange: (v: boolean) => void;
    onDBEngineChange: (v: string) => void;
  }

  let {
    open,
    qaName,
    qaTemplate,
    qaPHP,
    qaEditor,
    qaTLS,
    qaCreateDB,
    qaDBEngine,
    qaBusy,
    phpVersions,
    foundEditors,
    onClose,
    onSubmit,
    onNameChange,
    onTemplateChange,
    onPHPChange,
    onEditorChange,
    onTLSChange,
    onCreateDBChange,
    onDBEngineChange,
  }: Props = $props();
</script>

{#if open}
  <div class="modal-bg" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
    <div class="modal-card" role="dialog" aria-modal="true" aria-label="Quick App creator">
      <h3>Quick App creator</h3>
      <div class="qa-grid">
        <label class="qa-field">
          <span>Project name</span>
          <input type="text" placeholder="my-app" value={qaName} oninput={(e) => onNameChange((e.currentTarget as HTMLInputElement).value)} />
        </label>
        <label class="qa-field">
          <span>Template</span>
          <select value={qaTemplate} onchange={(e) => onTemplateChange((e.currentTarget as HTMLSelectElement).value)}>
            <option value="php">PHP starter</option>
            <option value="laravel">Laravel (composer)</option>
            <option value="wordpress">WordPress (latest.zip)</option>
            <option value="vite">Vite (npm)</option>
            <option value="go">Go API</option>
            <option value="static">Static HTML</option>
          </select>
        </label>
        <label class="qa-field">
          <span>PHP version override</span>
          <select value={qaPHP} onchange={(e) => onPHPChange((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">Use global default</option>
            {#each phpVersions as pv (pv.dir)}
              <option value={pv.version}>{pv.version} ({pv.source})</option>
            {/each}
          </select>
        </label>
        <label class="qa-field">
          <span>Preferred editor</span>
          <select value={qaEditor} onchange={(e) => onEditorChange((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">Use global default</option>
            {#each foundEditors as ed (ed.id)}
              <option value={ed.id}>{ed.name}</option>
            {/each}
          </select>
        </label>
        <label class="qa-chk"><input type="checkbox" checked={qaTLS} onchange={(e) => onTLSChange((e.currentTarget as HTMLInputElement).checked)} /> Generate local HTTPS cert</label>
        <label class="qa-chk"><input type="checkbox" checked={qaCreateDB} onchange={(e) => onCreateDBChange((e.currentTarget as HTMLInputElement).checked)} /> Create matching DB & write .env</label>
        {#if qaCreateDB}
          <label class="qa-field" style="grid-column:1 / -1;">
            <span>Database engine</span>
            <select value={qaDBEngine} onchange={(e) => onDBEngineChange((e.currentTarget as HTMLSelectElement).value)}>
              <option value="sqlite">SQLite (creates file + saves connection)</option>
              <option value="mysql">MySQL (uses local connection)</option>
              <option value="postgres">PostgreSQL (uses local connection)</option>
            </select>
          </label>
        {/if}
      </div>
      <div class="qa-actions">
        <button class="btn" type="button" onclick={onClose}>Cancel</button>
        <button class="btn btn-primary" type="button" disabled={qaBusy || !qaName.trim()} onclick={onSubmit}>
          {qaBusy ? 'Creating…' : 'Create project'}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .modal-bg { position: fixed; inset: 0; z-index: 90; display: grid; place-items: center; background: var(--overlay); }
  .modal-card { width: min(500px, calc(100vw - 32px)); padding: 20px; border-radius: 8px; background: var(--surface); border: 1px solid var(--border-strong); box-shadow: var(--shadow-lg); display: flex; flex-direction: column; gap: 14px; }
  .modal-card h3 { margin: 0; font-size: 16px; }
  .qa-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
  .qa-field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-2); }
  .qa-field input, .qa-field select { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .qa-chk { display: flex; align-items: center; gap: 8px; font-size: 13px; }
  .qa-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
