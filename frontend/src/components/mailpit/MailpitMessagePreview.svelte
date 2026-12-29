<script lang="ts">
  import { UiButton, UiDropdownMenu, type UiMenuItem } from '../ui';
  import type { MailpitLoopbackLinkCheck, MailpitMessageDiagnostics } from '../../modules/services/api';
  import type { MailpitExtractedAction, MailpitMessageDetail } from '../../lib/types';
  import { EMAIL_IFRAME_CSP, formatMailSize } from './mailpitHelpers';

  interface Props {
    selected: MailpitMessageDetail | null;
    selectedRaw: string;
    selectedHeaders: Record<string, string[]> | null;
    quickActions: MailpitExtractedAction[];
    diagnostics: MailpitMessageDiagnostics | null;
    linkChecks: MailpitLoopbackLinkCheck[] | null;
    diagBusy: boolean;
    linksBusy: boolean;
    savingAttachment: string;
    viewMode: 'text' | 'html' | 'headers' | 'raw';
    hasExternalImages: boolean;
    messageMenuItems: UiMenuItem[];
    onToggleHtml: () => void;
    onShowHeaders: () => void;
    onDiagnose: () => void;
    onCheckLinks: () => void;
    onCopyField: (text: string, label: string) => void;
    onSaveAttachment: (msgId: string, partId: string, fileName: string) => void;
  }

  let {
    selected,
    selectedRaw,
    selectedHeaders,
    quickActions,
    diagnostics,
    linkChecks,
    diagBusy,
    linksBusy,
    savingAttachment,
    viewMode,
    hasExternalImages,
    messageMenuItems,
    onToggleHtml,
    onShowHeaders,
    onDiagnose,
    onCheckLinks,
    onCopyField,
    onSaveAttachment,
  }: Props = $props();
</script>

<div class="preview">
  {#if !selected}
    <div class="wb-empty centered">
      <p class="wb-empty-desc">Select a message (or press j/k) to inspect its content.</p>
    </div>
  {:else}
    <div class="phead">
      <div class="phead-copy">
        <strong>{selected.subject || '(no subject)'}</strong>
        <div class="meta mono muted">
          {selected.from} → {selected.to}
          {#if selected.cc}
            · CC: {selected.cc}{/if}
        </div>
        {#if selected.tags && selected.tags.length > 0}
          <div class="tag-row">
            {#each selected.tags as tag (tag)}
              <span class="badge off">{tag}</span>
            {/each}
          </div>
        {/if}
        {#if quickActions.length > 0}
          <div class="quick-actions-row">
            {#each quickActions as act (`${act.kind}:${act.value}`)}
              <button
                class="qa-pill mono"
                type="button"
                title="Copy {act.value}"
                onclick={() => onCopyField(act.value, act.kind === 'otp' ? 'OTP code' : 'link')}
              >
                {act.kind === 'otp' ? `Copy ${act.value}` : `Copy ${act.label}`}
              </button>
            {/each}
          </div>
        {/if}
        {#if selected.attachments && selected.attachments.length > 0}
          <div class="meta mono muted att-list">
            {#each selected.attachments as att (att.partId)}
              <button
                class="att-btn mono"
                type="button"
                disabled={savingAttachment !== ''}
                title="Save {att.fileName} to dev0 downloads folder"
                onclick={() => onSaveAttachment(selected.id, att.partId, att.fileName)}
              >
                {savingAttachment === att.partId ? 'Saving…' : `${att.fileName} (${formatMailSize(att.size)})`}
              </button>
            {/each}
          </div>
        {/if}
      </div>
      <div class="row-gap-sm">
        {#if selected.html}
          <UiButton size="sm" variant="ghost" onclick={onToggleHtml}>
            {viewMode === 'html' ? 'Text' : 'HTML'}
          </UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" loading={diagBusy} disabled={diagBusy} onclick={onDiagnose}>
          Diagnose
        </UiButton>
        <UiButton size="sm" variant="ghost" loading={linksBusy} disabled={linksBusy} onclick={onCheckLinks}>
          Check links
        </UiButton>
        <UiButton size="sm" variant="ghost" onclick={onShowHeaders}>
          {viewMode === 'headers' ? 'Body' : 'Headers'}
        </UiButton>
        <UiButton
          variant="icon"
          size="sm"
          icon="copy"
          title="Copy message body"
          ariaLabel="Copy message body"
          onclick={() =>
            onCopyField(
              viewMode === 'html' ? selected.html : viewMode === 'raw' ? selectedRaw : selected.text || selected.html,
              viewMode,
            )}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Message actions"
          title="Message actions"
          items={messageMenuItems}
        />
      </div>
    </div>
    {#if diagnostics || linkChecks}
      <div class="diag-strip mono">
        {#if diagnostics}
          <div class="diag-row">
            <span class={['badge', { ok: Boolean(diagnostics.mimeValid), err: Boolean(!diagnostics.mimeValid) }]}>
              MIME {diagnostics.mimeValid ? 'ok' : 'invalid'}
            </span>
            <span
              class={[
                'badge',
                { ok: Boolean(diagnostics.spfStatus === 'present'), warn: Boolean(diagnostics.spfStatus === 'warn') },
              ]}
            >
              SPF {diagnostics.spfStatus}
            </span>
            <span
              class={[
                'badge',
                {
                  ok: Boolean(diagnostics.dkimStatus === 'present'),
                  err: Boolean(diagnostics.dkimStatus === 'invalid'),
                },
              ]}
            >
              DKIM {diagnostics.dkimStatus}
            </span>
            <span class="muted">{diagnostics.contentType}</span>
            {#if diagnostics.warnings?.length}
              <span class="text-warn">{diagnostics.warnings.join(' · ')}</span>
            {/if}
          </div>
        {/if}
        {#if linkChecks}
          <div class="diag-links">
            {#if linkChecks.length === 0}
              <span class="muted">No links detected in message body.</span>
            {:else}
              {#each linkChecks as lc (lc.url)}
                <div class="diag-row">
                  <span
                    class={[
                      'badge',
                      { ok: Boolean(lc.ok), err: Boolean(lc.loopback && !lc.ok), off: Boolean(!lc.loopback) },
                    ]}
                  >
                    {!lc.loopback ? 'skip' : lc.ok ? `${lc.statusCode}` : lc.statusCode || 'err'}
                  </span>
                  <span class="truncate">{lc.url}</span>
                  {#if lc.error}<span class="muted">({lc.error})</span>{/if}
                </div>
              {/each}
            {/if}
          </div>
        {/if}
      </div>
    {/if}
    {#if viewMode === 'raw'}
      <pre class="ptext">{selectedRaw || '(empty raw message)'}</pre>
    {:else if viewMode === 'headers'}
      <pre class="ptext">{selectedHeaders
          ? Object.entries(selectedHeaders)
              .sort(([a], [b]) => a.localeCompare(b))
              .map(([k, vals]) => `${k}: ${vals.join(', ')}`)
              .join('\n')
          : '(no headers)'}</pre>
    {:else if viewMode === 'html' && selected.html}
      {#if hasExternalImages}
        <div class="csp-note muted">External images blocked for safety.</div>
      {/if}
      <iframe class="frame" title="Email preview" sandbox="" srcdoc={`${EMAIL_IFRAME_CSP}${selected.html}`}></iframe>
    {:else}
      <pre class="ptext">{selected.text || selected.html || '(empty body)'}</pre>
    {/if}
  {/if}
</div>

<style>
  .preview {
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0;
  }
  .phead {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    gap: 8px;
  }
  .phead-copy {
    min-width: 0;
    flex: 1;
  }
  .meta {
    font-size: 0.7857rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tag-row {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 4px;
  }
  .diag-strip {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 6px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
    max-height: 120px;
    overflow-y: auto;
  }
  .diag-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }
  .diag-links {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .csp-note {
    padding: 5px 14px;
    font-size: 0.7857rem;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
  }
  .frame {
    flex: 1;
    border: none;
    background: var(--paper-bg);
  }
  .ptext {
    flex: 1;
    margin: 0;
    padding: 14px;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text);
  }
  .quick-actions-row,
  .att-list {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }
  .qa-pill,
  .att-btn {
    padding: 2px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--surface-2);
    color: var(--text);
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .qa-pill {
    border-color: var(--teal);
    color: var(--teal);
  }
  .qa-pill:hover,
  .qa-pill:focus-visible,
  .att-btn:hover,
  .att-btn:focus-visible {
    background: var(--surface-hover);
  }
</style>
