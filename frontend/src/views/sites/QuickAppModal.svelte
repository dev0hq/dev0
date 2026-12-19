<script lang="ts">
  import { UiDialog } from '../../components/ui';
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
    tld?: string;
    wwwRoot?: string;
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
    tld = 'test',
    wwwRoot = '',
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

  const SLUG_RE = /^[a-z0-9][a-z0-9-]*$/;
  const trimmedName = $derived(qaName.trim());
  const nameValid = $derived(SLUG_RE.test(trimmedName));
  const showNameError = $derived(trimmedName.length > 0 && !nameValid);
  const previewName = $derived(trimmedName || 'my-app');
  const previewDir = $derived(wwwRoot ? `${wwwRoot.replace(/[\\/]+$/, '')}\\${previewName}` : previewName);
  const previewUrl = $derived(`${qaTLS ? 'https' : 'http'}://${previewName}.${tld || 'test'}`);
</script>

<UiDialog
  {open}
  {onClose}
  ariaLabel="Quick App creator"
  level="dialog"
  width="500px"
  padding="20px"
  initialFocus="#qa-name"
  dismissible={!qaBusy}
>
  <form
    class="qa-form"
    onsubmit={(e) => {
      e.preventDefault();
      if (!qaBusy && nameValid) onSubmit();
    }}
  >
    <h3>Quick App creator</h3>
        <div class="qa-preview mono" aria-live="polite">
          <span>{previewUrl}</span>
          <span class="muted">→</span>
          <span class="preview-path" title={previewDir}>{previewDir}</span>
        </div>
        <div class="qa-grid">
          <label class="qa-field">
            <span>Project name</span>
            <input
              id="qa-name"
              type="text"
              placeholder="my-app"
              disabled={qaBusy}
              aria-invalid={showNameError}
              value={qaName}
              oninput={(e) => onNameChange((e.currentTarget as HTMLInputElement).value)}
            />
            {#if showNameError}
              <span class="field-err" role="alert">
                Use lowercase letters, digits, and hyphens (start with a letter or digit).
              </span>
            {/if}
          </label>
          <label class="qa-field">
            <span>Template</span>
            <select
              disabled={qaBusy}
              value={qaTemplate}
              onchange={(e) => onTemplateChange((e.currentTarget as HTMLSelectElement).value)}
            >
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
            <select
              disabled={qaBusy}
              value={qaPHP}
              onchange={(e) => onPHPChange((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">Use global default</option>
              {#each phpVersions as pv (pv.dir)}
                <option value={pv.version}>{pv.version} ({pv.source})</option>
              {/each}
            </select>
          </label>
          <label class="qa-field">
            <span>Preferred editor</span>
            <select
              disabled={qaBusy}
              value={qaEditor}
              onchange={(e) => onEditorChange((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">Use global default</option>
              {#each foundEditors as ed (ed.id)}
                <option value={ed.id}>{ed.name}</option>
              {/each}
            </select>
          </label>
          <label class="qa-chk">
            <input
              type="checkbox"
              disabled={qaBusy}
              checked={qaTLS}
              onchange={(e) => onTLSChange((e.currentTarget as HTMLInputElement).checked)}
            /> Generate local HTTPS cert
          </label>
          <label class="qa-chk">
            <input
              type="checkbox"
              disabled={qaBusy}
              checked={qaCreateDB}
              onchange={(e) => onCreateDBChange((e.currentTarget as HTMLInputElement).checked)}
            /> Create matching DB & write .env
          </label>
          {#if qaCreateDB}
            <label class="qa-field" style="grid-column:1 / -1;">
              <span>Database engine</span>
              <select
                disabled={qaBusy}
                value={qaDBEngine}
                onchange={(e) => onDBEngineChange((e.currentTarget as HTMLSelectElement).value)}
              >
                <option value="sqlite">SQLite (creates file + saves connection)</option>
                <option value="mysql">MySQL (uses local connection)</option>
                <option value="postgres">PostgreSQL (uses local connection)</option>
              </select>
            </label>
          {/if}
        </div>
        <div class="qa-actions">
          <button class="btn" type="button" disabled={qaBusy} onclick={onClose}>Cancel</button>
          <button class="btn btn-primary" type="submit" disabled={qaBusy || !nameValid}>
            {qaBusy ? 'Creating…' : 'Create project'}
          </button>
        </div>
      </form>
</UiDialog>

<style>
  .qa-form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .qa-form h3 {
    margin: 0;
    font-size: 16px;
  }
  .qa-preview {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--border);
    background: var(--bg-deep);
    font-size: 12px;
    color: var(--text-2);
  }
  .preview-path {
    overflow-wrap: anywhere;
  }
  .qa-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }
  .qa-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-2);
  }
  .qa-field input,
  .qa-field select {
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 13px;
  }
  .field-err {
    font-size: 12px;
    color: var(--red);
  }
  .qa-chk {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
  }
  .qa-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  @media (max-width: 560px) {
    .qa-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
