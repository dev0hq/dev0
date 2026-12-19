<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { backend } from '../lib/backend';
  import type { DiffFile, GitAccount, PullRequest, Site } from '../lib/types';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
  }

  const PATCH_PREVIEW_LIMIT = 32 * 1024;

  let { sites, onLog }: Props = $props();
  let accounts = $state<GitAccount[]>([]);
  let prs = $state<PullRequest[]>([]);
  let diffs = $state<DiffFile[]>([]);
  let scope = $state<'authored' | 'review'>('authored');
  let selectedPR = $state<PullRequest | null>(null);
  let expandedDiffs = $state<Record<string, boolean>>({});
  let fullPatchDiffs = $state<Record<string, boolean>>({});
  let loadingDiff = $state(false);
  let errMsg = $state('');
  let removeTarget = $state<GitAccount | null>(null);
  let prsSeq = 0;
  let diffSeq = 0;

  let provider = $state<'github' | 'gitlab'>('github');
  let label = $state('');
  let baseUrl = $state('https://api.github.com');
  let pat = $state('');
  let labelInputEl: HTMLInputElement | undefined = $state();

  async function refresh() {
    accounts = await backend.listGitAccounts();
    if (accounts.length > 0) {
      await loadPRs();
    }
  }

  async function loadPRs() {
    const seq = ++prsSeq;
    const reqScope = scope;
    errMsg = '';
    try {
      const next = await backend.listPullRequests(reqScope);
      if (seq !== prsSeq) return;
      prs = next;
    } catch (err) {
      if (seq !== prsSeq) return;
      errMsg = String(err);
    }
  }

  function isAllowedGitBaseURL(raw: string): boolean {
    let parsed: URL;
    try {
      parsed = new URL(raw.trim());
    } catch {
      return false;
    }
    if (parsed.protocol === 'https:') return true;
    if (parsed.protocol === 'http:') {
      const host = parsed.hostname.toLowerCase();
      return host === '127.0.0.1' || host === 'localhost' || host === '[::1]' || host === '::1';
    }
    return false;
  }

  async function saveAccount() {
    errMsg = '';
    const cleanLabel = label.trim();
    const cleanURL = baseUrl.trim();
    const token = pat.trim();
    if (!cleanLabel || !token) return;
    if (!isAllowedGitBaseURL(cleanURL)) {
      errMsg = 'Base URL must use https:// (http:// is allowed only for 127.0.0.1, ::1, or localhost).';
      return;
    }
    try {
      await backend.saveGitAccount({ id: '', provider, label: cleanLabel, baseUrl: cleanURL, enabled: true }, token);
      label = '';
      onLog('reviews', 'ok', `connected ${provider} PAT via Windows Credential Manager`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      pat = '';
    }
  }

  async function viewDiff(pr: PullRequest) {
    const seq = ++diffSeq;
    selectedPR = pr;
    diffs = [];
    expandedDiffs = {};
    fullPatchDiffs = {};
    loadingDiff = true;
    errMsg = '';
    try {
      const next = await backend.getPullRequestDiff(pr.accountId, pr.repo, pr.number);
      if (seq !== diffSeq) return;
      diffs = next;
    } catch (err) {
      if (seq !== diffSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === diffSeq) loadingDiff = false;
    }
  }

  function closeDiff() {
    diffSeq++;
    selectedPR = null;
    diffs = [];
    expandedDiffs = {};
    fullPatchDiffs = {};
    loadingDiff = false;
  }

  async function checkoutLocal(pr: PullRequest) {
    const match = sites.find((s) => s.git.remote && s.git.remote.toLowerCase().includes(pr.repo.toLowerCase()));
    if (!match) {
      onLog('reviews', 'warn', `no local site matched remote ${pr.repo}`);
      return;
    }
    try {
      await backend.checkoutBranch(match.path, pr.headBranch);
      onLog('reviews', 'ok', `checked out ${pr.headBranch} in ${match.domain}`);
    } catch (err) {
      onLog('reviews', 'err', String(err));
    }
  }

  onMount(refresh);
</script>

<div class="page-head">
  <div>
    <h1>Reviews</h1>
    <p class="page-sub">Read-only GitHub and GitLab (incl. self-hosted) PR/MR inbox using PATs stored in Windows Credential Manager.</p>
  </div>
  <div class="actions">
    <button class="btn {scope === 'authored' ? 'btn-primary' : ''}" type="button" onclick={() => { scope = 'authored'; loadPRs(); }}>Authored</button>
    <button class="btn {scope === 'review' ? 'btn-primary' : ''}" type="button" onclick={() => { scope = 'review'; loadPRs(); }}>Awaiting review</button>
    <button class="btn" type="button" onclick={loadPRs}>Refresh</button>
  </div>
</div>

{#if errMsg}
  <div class="err-box">{errMsg}</div>
{/if}

<div class="split-2">
  <section class="panel">
    <div class="panel-head"><span>PAT accounts ({accounts.length})</span><span class="mono muted">Read-only scopes</span></div>
    <div class="panel-body stack">
      {#each accounts as a (a.id)}
        <div class="acct-row">
          <div>
            <strong>{a.label}</strong>
            <div class="mono muted">{a.provider} ({a.baseUrl})</div>
          </div>
          <button class="btn btn-sm" type="button" onclick={() => (removeTarget = a)}>Remove</button>
        </div>
      {/each}
      <div class="stack" style="padding-top:10px;border-top:1px solid var(--border);">
        <label class="field">
          <span>Provider</span>
          <select bind:value={provider} onchange={() => (baseUrl = provider === 'gitlab' ? 'https://gitlab.com' : 'https://api.github.com')}>
            <option value="github">GitHub</option>
            <option value="gitlab">GitLab (or self-hosted)</option>
          </select>
        </label>
        <label class="field">
          <span>Account label</span>
          <input bind:this={labelInputEl} placeholder="Work GitLab" bind:value={label} />
        </label>
        <label class="field">
          <span>Base URL</span>
          <input placeholder="https://api.github.com" bind:value={baseUrl} />
        </label>
        <label class="field">
          <span>Personal access token (read-only)</span>
          <input type="password" placeholder="read_api or Pull requests: read" bind:value={pat} />
        </label>
        <button class="btn btn-primary" type="button" onclick={saveAccount}>Add PAT account</button>
      </div>
    </div>
  </section>

  <section class="panel">
    <div class="panel-head"><span>Open PRs / MRs ({prs.length})</span><span class="mono muted">ETag cached</span></div>
    <div class="panel-body stack">
      {#if prs.length === 0}
        <div class="empty-state">
          <p>{accounts.length === 0 ? 'Connect a read-only GitHub or GitLab PAT to load open pull/merge requests.' : 'No open pull/merge requests found for this scope.'}</p>
          {#if accounts.length === 0}
            <button class="btn btn-sm" type="button" onclick={() => labelInputEl?.focus()}>Add PAT account</button>
          {:else}
            <button class="btn btn-sm" type="button" onclick={loadPRs}>Refresh</button>
          {/if}
        </div>
      {:else}
        {#each prs as pr (pr.id)}
          <div class="pr-row">
            <div>
              <strong>{pr.title}</strong>
              <div class="mono muted">{pr.repo} #{pr.number} ({pr.author})</div>
            </div>
            <div class="actions">
              <span class="badge {pr.ciStatus === 'success' ? 'ok' : pr.ciStatus === 'failed' ? 'red' : 'off'}">{pr.ciStatus}</span>
              <button class="btn btn-sm" type="button" onclick={() => viewDiff(pr)}>Diff</button>
              {#if pr.headBranch}
                <button class="btn btn-sm" type="button" onclick={() => checkoutLocal(pr)}>Checkout</button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>
</div>

{#if selectedPR}
  <section class="panel">
    <div class="panel-head">
      <span>Diff — {selectedPR.repo} #{selectedPR.number} ({diffs.length} files)</span>
      <button class="btn btn-sm" type="button" onclick={closeDiff}>Close</button>
    </div>
    <div class="diff-list">
      {#if loadingDiff}
        <div class="muted" style="padding:12px 14px;">Loading diff…</div>
      {:else if diffs.length === 0}
        <div class="muted" style="padding:12px 14px;">No file diffs returned.</div>
      {:else}
        {#each diffs as df (df.path)}
          {@const isExpanded = Boolean(expandedDiffs[df.path])}
          {@const patchText = df.patch || ''}
          {@const isTrunc = patchText.length > PATCH_PREVIEW_LIMIT && !fullPatchDiffs[df.path]}
          <div class="diff-file">
            <button
              class="mono file-name"
              type="button"
              aria-expanded={isExpanded}
              onclick={() => {
                expandedDiffs = { ...expandedDiffs, [df.path]: !isExpanded };
              }}
            >
              <span class="file-path">{df.path}</span>
              <span class="muted file-meta">{isExpanded ? 'Hide' : 'Show'}</span>
            </button>
            {#if isExpanded}
              <pre class="patch">{!patchText ? '(binary or empty diff)' : isTrunc ? `${patchText.slice(0, PATCH_PREVIEW_LIMIT)}\n… (truncated at 32 KiB of ${patchText.length} chars)` : patchText}</pre>
              {#if patchText.length > PATCH_PREVIEW_LIMIT}
                <div class="patch-actions">
                  <button
                    class="btn btn-sm"
                    type="button"
                    onclick={() => {
                      fullPatchDiffs = { ...fullPatchDiffs, [df.path]: !fullPatchDiffs[df.path] };
                    }}
                  >
                    {fullPatchDiffs[df.path] ? 'Show 32 KiB preview' : `Show full patch (${Math.ceil(patchText.length / 1024)} KiB)`}
                  </button>
                </div>
              {/if}
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  </section>
{/if}

<ConfirmModal
  open={removeTarget !== null}
  title={`Remove "${removeTarget?.label ?? ''}"?`}
  message="This removes the account reference and deletes its stored PAT from Windows Credential Manager."
  confirmLabel="Remove account"
  danger={true}
  onCancel={() => (removeTarget = null)}
  onConfirm={() => {
    const tgt = removeTarget;
    removeTarget = null;
    if (tgt) {
      backend
        .deleteGitAccount(tgt.id)
        .then(() => {
          onLog('reviews', 'ok', `removed ${tgt.label}`);
          return refresh();
        })
        .catch((err) => {
          errMsg = String(err);
          onLog('reviews', 'err', String(err));
        });
    }
  }}
/>

<style>
  .split-2 { display: grid; grid-template-columns: 320px 1fr; gap: 16px; }
  .stack { display: flex; flex-direction: column; gap: 8px; }
  .field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-2); }
  input, select { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .acct-row, .pr-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); }
  .diff-list { max-height: 360px; overflow-y: auto; }
  .diff-file { border-bottom: 1px solid var(--border); }
  .file-name { width: 100%; display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 8px 14px; background: var(--bg-ctx); border: none; border-bottom: 1px solid var(--border); font-weight: 600; text-align: left; cursor: pointer; color: var(--text); }
  .file-path { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .file-meta { font-size: 12px; font-weight: 400; flex: none; }
  .patch { margin: 0; padding: 12px 14px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 12px; overflow-x: auto; white-space: pre; }
  .patch-actions { padding: 8px 14px; background: var(--bg-ctx); border-top: 1px solid var(--border); }
  .err-box { padding: 10px 14px; border-radius: 5px; background: var(--red-bg); color: var(--red); border: 1px solid var(--red-border); }
  @media (max-width: 1080px) { .split-2 { grid-template-columns: 1fr; } }
</style>
