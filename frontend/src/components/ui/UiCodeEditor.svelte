<script lang="ts" module>
  export type CodeEditorLang = 'env' | 'sql' | 'json' | 'conf' | 'diff' | 'text';
</script>

<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import type { CodeEditorController } from './codeEditorEngine';

  interface Props {
    value?: string;
    onchange?: (value: string) => void;
    lang?: CodeEditorLang;
    readOnly?: boolean;
    lineNumbers?: boolean;
    placeholder?: string;
    minHeight?: string;
    maxHeight?: string;
    onRun?: () => void;
    onSave?: () => void;
    ariaLabel?: string;
    className?: string;
    sqlSchema?: Record<string, string[]>;
  }

  let {
    value = $bindable(''),
    onchange,
    lang = 'text',
    readOnly = false,
    lineNumbers = true,
    placeholder = '',
    minHeight = '',
    maxHeight = '',
    onRun,
    onSave,
    ariaLabel = 'Code editor',
    className = '',
    sqlSchema,
  }: Props = $props();

  let hostEl: HTMLDivElement | undefined = $state();
  let controller: CodeEditorController | null = null;
  let destroyed = false;
  let pendingFocus = false;

  export function focus() {
    if (controller) {
      controller.focus();
    } else {
      pendingFocus = true;
    }
  }

  onMount(() => {
    void import('./codeEditorEngine').then(({ createCodeEditorController }) => {
      if (destroyed || !hostEl) return;
      controller = createCodeEditorController({
        hostEl,
        value,
        lang,
        readOnly,
        lineNumbers,
        placeholder,
        ariaLabel,
        sqlSchema,
        onRun,
        onSave,
        onDocChange: (next) => {
          value = next;
          onchange?.(next);
        },
      });
      if (pendingFocus) {
        pendingFocus = false;
        controller.focus();
      }
    });
  });

  $effect(() => {
    const nextVal = value;
    untrack(() => controller?.setValue(nextVal));
  });

  $effect(() => {
    const nextLang = lang;
    const nextSchema = sqlSchema;
    untrack(() => controller?.setLanguage(nextLang, nextSchema));
  });

  $effect(() => {
    const nextReadOnly = readOnly;
    const nextOnRun = onRun;
    const nextOnSave = onSave;
    untrack(() => controller?.setInteraction(nextReadOnly, nextOnRun, nextOnSave));
  });

  $effect(() => {
    const showLineNumbers = lineNumbers;
    untrack(() => controller?.setLineNumbers(showLineNumbers));
  });

  $effect(() => {
    const nextPlaceholder = placeholder;
    untrack(() => controller?.setPlaceholder(nextPlaceholder));
  });

  $effect(() => {
    const nextAria = ariaLabel;
    untrack(() => controller?.setAriaLabel(nextAria));
  });

  onDestroy(() => {
    destroyed = true;
    pendingFocus = false;
    controller?.destroy();
    controller = null;
  });
</script>

<div
  class={[`ui-code-editor ${className}`, { 'is-readonly': Boolean(readOnly), 'has-max-height': Boolean(maxHeight) }]}
  style:min-height={minHeight || undefined}
  style:max-height={maxHeight || undefined}
  bind:this={hostEl}
></div>

<style>
  .ui-code-editor {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    width: 100%;
    overflow: hidden;
    background: var(--bg-deep);
  }
  .ui-code-editor :global(.cm-editor) {
    flex: 1;
    min-height: 0;
    height: 100%;
  }
  .ui-code-editor.has-max-height {
    flex: 0 1 auto;
  }
  .ui-code-editor.has-max-height :global(.cm-editor) {
    height: auto;
    max-height: inherit;
  }
</style>
