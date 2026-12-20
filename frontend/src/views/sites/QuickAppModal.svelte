<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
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

  const TEMPLATE_ITEMS: UiSelectItem[] = [
    { value: 'php', label: 'PHP starter' },
    { value: 'laravel', label: 'Laravel (composer)' },
    { value: 'symfony', label: 'Symfony starter' },
    { value: 'wordpress', label: 'WordPress (latest.zip)' },
    { value: 'vite', label: 'Vite (npm)' },
    { value: 'react', label: 'React starter' },
    { value: 'vue', label: 'Vue starter' },
    { value: 'svelte', label: 'Svelte starter' },
    { value: 'nextjs', label: 'Next.js starter' },
    { value: 'express', label: 'Express (Node.js)' },
    { value: 'django', label: 'Django (Python)' },
    { value: 'go', label: 'Go API' },
    { value: 'static', label: 'Static HTML' },
  ];

  const DB_ENGINE_ITEMS: UiSelectItem[] = [
    { value: 'sqlite', label: 'SQLite (creates file + saves connection)' },
    { value: 'mysql', label: 'MySQL (uses local connection)' },
    { value: 'postgres', label: 'PostgreSQL (uses local connection)' },
  ];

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

  const phpSelectItems = $derived.by((): UiSelectItem[] => [
    { value: '', label: 'Use global default' },
    ...phpVersions.map((pv) => ({ value: pv.version, label: `${pv.version} (${pv.source})` })),
  ]);

  const editorSelectItems = $derived.by((): UiSelectItem[] => [
    { value: '', label: 'Use global default' },
    ...foundEditors.map((ed) => ({ value: ed.id, label: ed.name })),
  ]);
</script>

<UiDialog
  {open}
  {onClose}
  title="Quick App creator"
  level="dialog"
  width="500px"
  padding="20px"
  initialFocus="#qa-name"
  dismissible={!qaBusy}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      if (!qaBusy && nameValid) onSubmit();
    }}
  >
    <div class="qa-preview mono" aria-live="polite">
      <span>{previewUrl}</span>
      <span class="muted">→</span>
      <span class="preview-path" title={previewDir}>{previewDir}</span>
    </div>
    <div class="form-grid-2">
      <UiFormField
        label="Project name"
        forId="qa-name"
        error={showNameError ? 'Use lowercase letters, digits, and hyphens (start with a letter or digit).' : undefined}
      >
        <input
          id="qa-name"
          class="ui-input"
          type="text"
          placeholder="my-app"
          disabled={qaBusy}
          aria-invalid={showNameError}
          value={qaName}
          oninput={(e) => onNameChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField label="Template" forId="qa-template">
        <UiSelect
          id="qa-template"
          items={TEMPLATE_ITEMS}
          value={qaTemplate}
          disabled={qaBusy}
          fullWidth
          onValueChange={onTemplateChange}
        />
      </UiFormField>
      <UiFormField label="PHP version override" forId="qa-php">
        <UiSelect
          id="qa-php"
          items={phpSelectItems}
          value={qaPHP}
          disabled={qaBusy}
          fullWidth
          onValueChange={onPHPChange}
        />
      </UiFormField>
      <UiFormField label="Preferred editor" forId="qa-editor">
        <UiSelect
          id="qa-editor"
          items={editorSelectItems}
          value={qaEditor}
          disabled={qaBusy}
          fullWidth
          onValueChange={onEditorChange}
        />
      </UiFormField>
    </div>
    <div class="check-list">
      <label class="check-row qa-check-row">
        <span class="check-row-meta">
          <span class="check-row-title">Generate local HTTPS certificate</span>
        </span>
        <input
          type="checkbox"
          disabled={qaBusy}
          checked={qaTLS}
          onchange={(e) => onTLSChange((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
      <label class="check-row qa-check-row">
        <span class="check-row-meta">
          <span class="check-row-title">Create matching database &amp; write .env</span>
        </span>
        <input
          type="checkbox"
          disabled={qaBusy}
          checked={qaCreateDB}
          onchange={(e) => onCreateDBChange((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
    </div>
    {#if qaCreateDB}
      <UiFormField label="Database engine" forId="qa-db-engine">
        <UiSelect
          id="qa-db-engine"
          items={DB_ENGINE_ITEMS}
          value={qaDBEngine}
          disabled={qaBusy}
          fullWidth
          onValueChange={onDBEngineChange}
        />
      </UiFormField>
    {/if}
    <div class="form-actions">
      <UiButton disabled={qaBusy} onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" loading={qaBusy} disabled={qaBusy || !nameValid}>
        {qaBusy ? 'Creating…' : 'Create project'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .qa-preview {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border);
    background: var(--bg-deep);
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .preview-path {
    overflow-wrap: anywhere;
  }
  .check-list {
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .qa-check-row {
    padding: 10px 0;
    cursor: pointer;
  }
  .qa-check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
</style>
