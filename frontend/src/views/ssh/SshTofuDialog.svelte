<script lang="ts">
  import { UiButton, UiDialog } from '../../components/ui';
  import type { TofuModalState } from './sshHelpers';

  interface Props {
    tofuModal: TofuModalState | null;
    onCancel: () => void;
    onCopyFingerprint: () => void;
    onTrustAndRetry: () => void;
    onOpenSafetySettings?: () => void;
  }

  let { tofuModal, onCancel, onCopyFingerprint, onTrustAndRetry, onOpenSafetySettings }: Props = $props();
</script>

<UiDialog
  open={Boolean(tofuModal)}
  onClose={onCancel}
  title="Verify host key fingerprint"
  level="top"
  width="520px"
  initialFocus=".tofu-cancel"
>
  {#if tofuModal}
    <div class="stack">
      <p class="tofu-lead">
        First connection to <strong>{tofuModal.host}</strong> ({tofuModal.keyType}). Confirm this fingerprint
        out-of-band before trusting.
      </p>
      <div class="tofu-warn">
        Accepting an unverified or unexpected host key can expose credentials to a man-in-the-middle (MITM) attack.
      </div>
      <div class="fp-row">
        <pre class="fp">{tofuModal.fp}</pre>
        <UiButton size="sm" icon="copy" onclick={onCopyFingerprint}>Copy fingerprint</UiButton>
      </div>
      <div class="tofu-note">
        If a previously trusted host rotated keys (<code>HOST KEY CHANGED</code>), revoke the old entry in
        {#if onOpenSafetySettings}
          <button
            class="link-btn"
            type="button"
            onclick={() => {
              onCancel();
              onOpenSafetySettings();
            }}
          >
            Settings → Safety
          </button>
        {:else}
          Settings → Safety
        {/if}.
      </div>
      <div class="form-actions">
        <UiButton className="tofu-cancel" onclick={onCancel}>Cancel</UiButton>
        <UiButton variant="primary" onclick={onTrustAndRetry}>Trust and connect</UiButton>
      </div>
    </div>
  {/if}
</UiDialog>

<style>
  .tofu-lead {
    margin: 0;
    font-size: 0.9286rem;
  }
  .tofu-warn {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
    line-height: 1.45;
  }
  .fp-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .fp {
    flex: 1;
    min-width: 0;
    margin: 0;
    padding: 10px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    overflow-x: auto;
  }
  .tofu-note {
    font-size: 0.8571rem;
    color: var(--text-2);
    line-height: 1.45;
  }
  .link-btn {
    color: var(--accent);
    text-decoration: underline;
    font-size: inherit;
    padding: 0;
  }
</style>
