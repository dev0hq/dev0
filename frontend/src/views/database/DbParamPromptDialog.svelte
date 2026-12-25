<script lang="ts">
  import { untrack } from 'svelte';
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';
  import { extractSqlParams, substituteSqlParams } from './sqlParams';

  interface Props {
    open: boolean;
    sql: string;
    initialValues?: Record<string, string>;
    onCancel: () => void;
    onSubmit: (resolvedSql: string, values: Record<string, string>) => void;
  }

  let { open, sql, initialValues = {}, onCancel, onSubmit }: Props = $props();

  let values = $state<Record<string, string>>({});

  const params = $derived(extractSqlParams(sql));
  const previewSql = $derived(substituteSqlParams(sql, values));

  $effect(() => {
    if (!open) return;
    const prev = untrack(() => values);
    const next: Record<string, string> = {};
    for (const p of extractSqlParams(sql)) {
      next[p.name] = initialValues[p.name] ?? prev[p.name] ?? '';
    }
    values = next;
  });

  function handleSubmit() {
    onSubmit(substituteSqlParams(sql, values), { ...values });
  }
</script>

<UiDialog
  {open}
  title="Query parameters"
  description="Values are safely escaped before execution. Enter NULL, true/false, numbers, or text."
  width="560px"
  onClose={onCancel}
>
  <form
    class="pp-form"
    onsubmit={(e) => {
      e.preventDefault();
      handleSubmit();
    }}
  >
    <div class="pp-grid">
      {#each params as p (p.name)}
        <UiFormField
          forId={`sql-param-${p.name}`}
          label={p.styles.includes('mustache') && p.styles.includes('colon')
            ? `:${p.name} / {{${p.name}}}`
            : p.styles.includes('mustache')
              ? `{{${p.name}}}`
              : `:${p.name}`}
        >
          <input
            id={`sql-param-${p.name}`}
            class="ui-input mono"
            type="text"
            placeholder="value (blank = '')"
            value={values[p.name] ?? ''}
            oninput={(e) => (values = { ...values, [p.name]: (e.currentTarget as HTMLInputElement).value })}
          />
        </UiFormField>
      {/each}
    </div>

    <div class="pp-preview-wrap">
      <span class="pp-preview-label muted">Resolved SQL preview</span>
      <pre class="pp-preview mono">{previewSql}</pre>
    </div>

    <div class="pp-actions">
      <UiButton variant="ghost" onclick={onCancel}>Cancel</UiButton>
      <UiButton variant="primary" icon="play" type="submit">Run query</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .pp-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .pp-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
    gap: 10px;
  }
  .pp-preview-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pp-preview-label {
    font-size: 0.7857rem;
    font-weight: 600;
  }
  .pp-preview {
    margin: 0;
    padding: 8px 10px;
    max-height: 150px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--term-text);
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .pp-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding-top: 4px;
  }
</style>
