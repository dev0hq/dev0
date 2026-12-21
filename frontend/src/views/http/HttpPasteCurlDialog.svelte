<script lang="ts">
  import { UiButton, UiDialog } from '../../components/ui';
  import { parseCurlCommand, type ParsedCurl } from './httpHelpers';

  interface Props {
    open: boolean;
    onClose: () => void;
    onApply: (parsed: ParsedCurl) => void;
  }

  let { open, onClose, onApply }: Props = $props();

  let pasteCurlText = $state('');
  let pasteCurlErr = $state('');

  $effect(() => {
    if (open) {
      pasteCurlErr = '';
    }
  });

  function applyPasteCurl() {
    pasteCurlErr = '';
    const { result, error } = parseCurlCommand(pasteCurlText);
    if (error || !result) {
      pasteCurlErr = error ?? 'Invalid cURL command.';
      return;
    }
    pasteCurlText = '';
    onApply(result);
  }
</script>

<UiDialog {open} {onClose} title="Paste cURL" level="modal" width="560px" initialFocus="textarea">
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      applyPasteCurl();
    }}
  >
    <textarea
      class="ui-textarea mono curl-ta"
      aria-label="cURL command text"
      placeholder={'curl -X POST https://myapp.test/api -H "Content-Type: application/json" -d \'{"ok":true}\''}
      bind:value={pasteCurlText}></textarea>
    {#if pasteCurlErr}<div class="field-error" role="alert">{pasteCurlErr}</div>{/if}
    <div class="form-actions">
      <UiButton onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit">Import cURL</UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .curl-ta {
    width: 100%;
    min-height: 120px;
    font-size: 0.8571rem;
    resize: vertical;
  }
</style>
