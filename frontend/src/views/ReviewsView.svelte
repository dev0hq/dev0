<script lang="ts">
  import { onMount, tick } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { coreApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { reviewsApi } from '../modules/reviews/api';
  import { copyText } from '../lib/ui';
  import type { DiffFile, GitAccount, PullRequest, Site } from '../lib/types';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
    onSitesChanged?: () => void;
  }

  const PATCH_PREVIEW_LIMIT = 32 * 1024;

  let { sites, onLog, onSitesChanged }: Props = $props();
  let accounts = $state.raw<GitAccount[]>([]);
  let providers = $state.raw<string[]>(['github', 'gitlab']);
  let prs = $state.raw<PullRequest[]>([]);
  let prPage = $state(1);
  let diffs = $state.raw<DiffFile[]>([]);
  let scope = $state<'authored' | 'review'>('authored');
  let selectedPR = $state.raw<PullRequest | null>(null);
  let expandedDiffs = $state<Record<string, boolean>>({});
  let fullPatchDiffs = $state<Record<string, boolean>>({});
  let diffFilter = $state('');
  let diffPanelEl: HTMLElement | undefined = $state();

  let loadingAccounts = $state(false);
  let loadingPRs = $state(false);
  let loadingDiff = $state(false);
  let errMsg = $state('');
  let formErr = $state('');
  let removeTarget = $state<GitAccount | null>(null);
  let dirtyCheckoutTarget = $state<{ pr: PullRequest; site: Site } | null>(null);
  let checkingOutId = $state('');

  let searchQuery = $state('');
  let filterAccountId = $state('');
  let filterCI = $state<'all' | 'success' | 'pending' | 'failed'>('all');
  let hideDrafts = $state(false);
  let sortBy = $state<'updated' | 'title'>('updated');
  let showPAT = $state(false);

  let formOpen = $state(false);
  let editingAcctId = $state('');
  let provider = $state<string>('github');
  let label = $state('');
  let baseUrl = $state('https://api.github.com');
  let pat = $state('');
  let labelInputEl: HTMLInputElement | undefined = $state();

  let prsSeq = 0;
  let diffSeq = 0;

  function normalizeRepoSlug(raw: string): string {
    let s = raw.trim().toLowerCase();
    if (!s) return '';
    // git@host:owner/repo(.git)
    const scpMatch = s.match(/^[^@/\s]+@[^:\s]+:(.+)$/);
    if (scpMatch) {
      s = scpMatch[1];
    } else if (/^[a-z]+:\/\//.test(s)) {
      try {
        s = new URL(s).pathname;
      } catch {
        // Keep raw string fallback.
      }
    }
    return s
      .replace(/^\/+/, '')
      .replace(/\/+$/, '')
      .replace(/\.git$/i, '');
  }

  const siteByRemoteSlug = $derived.by(() => {
    const map = new Map<string, Site>();
    for (const s of sites) {
      if (!s.git.remote) continue;
      const slug = normalizeRepoSlug(s.git.remote);
      if (slug && !map.has(slug)) map.set(slug, s);
    }
    return map;
  });

  const matchedSiteByPR = $derived.by(() => {
    const map = new Map<string, Site | null>();
    const bySlug = siteByRemoteSlug;
    for (const pr of prs) {
      const repoNorm = normalizeRepoSlug(pr.repo);
      map.set(pr.id, repoNorm ? (bySlug.get(repoNorm) ?? null) : null);
    }
    return map;
  });

  function ciBadgeTone(status: string): string {
    const st = status.toLowerCase();
    if (st === 'success' || st === 'passed') return 'ok';
    if (st === 'pending' || st === 'running' || st === 'queued') return 'warn';
    if (st === 'failed' || st === 'failure' || st === 'error') return 'red';
    return 'off';
  }

  function formatRelativeTime(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw;
    const diffSec = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
    if (diffSec < 60) return `${diffSec}s ago`;
    const mins = Math.floor(diffSec / 60);
    if (mins < 60) return `${mins}m ago`;
    const hrs = Math.floor(mins / 60);
    if (hrs < 48) return `${hrs}h ago`;
    return `${Math.floor(hrs / 24)}d ago`;
  }

  interface DiffLine {
    line: string;
    kind: 'add' | 'del' | 'hunk' | 'meta' | 'ctx';
  }
  interface CachedPatchLines {
    preview: DiffLine[];
    full?: DiffLine[];
    truncated: boolean;
  }

  const diffCountsCache = new WeakMap<DiffFile, { adds: number; dels: number }>();
  const patchLinesCache = new WeakMap<DiffFile, CachedPatchLines>();

  function diffCounts(df: DiffFile): { adds: number; dels: number } {
    const cached = diffCountsCache.get(df);
    if (cached) return cached;
    const patch = df.patch || '';
    let adds = 0;
    let dels = 0;
    if (patch) {
      let start = 0;
      const len = patch.length;
      while (start < len) {
        const nl = patch.indexOf('\n', start);
        const end = nl === -1 ? len : nl;
        const ch = patch.charCodeAt(start);
        if (
          ch === 43 /* '+' */ &&
          !(end - start >= 3 && patch.charCodeAt(start + 1) === 43 && patch.charCodeAt(start + 2) === 43)
        ) {
          adds++;
        } else if (
          ch === 45 /* '-' */ &&
          !(end - start >= 3 && patch.charCodeAt(start + 1) === 45 && patch.charCodeAt(start + 2) === 45)
        ) {
          dels++;
        }
        start = nl === -1 ? len : nl + 1;
      }
    }
    const out = { adds, dels };
    diffCountsCache.set(df, out);
    return out;
  }

  function diffLineKind(line: string): 'add' | 'del' | 'hunk' | 'meta' | 'ctx' {
    if (line.startsWith('@@')) return 'hunk';
    if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('diff --git')) return 'meta';
    if (line.startsWith('+')) return 'add';
    if (line.startsWith('-')) return 'del';
    return 'ctx';
  }

  function splitClassifiedLines(text: string): DiffLine[] {
    const parts = text.split('\n');
    const out: DiffLine[] = new Array(parts.length);
    for (let i = 0; i < parts.length; i++) {
      const line = parts[i];
      out[i] = { line, kind: diffLineKind(line) };
    }
    return out;
  }

  function getPatchLines(df: DiffFile, showFull: boolean): DiffLine[] {
    const patchText = df.patch || '';
    if (!patchText) return [];
    let entry = patchLinesCache.get(df);
    if (!entry) {
      const truncated = patchText.length > PATCH_PREVIEW_LIMIT;
      const previewText = truncated ? patchText.slice(0, PATCH_PREVIEW_LIMIT) : patchText;
      entry = { preview: splitClassifiedLines(previewText), truncated };
      patchLinesCache.set(df, entry);
    }
    if (showFull && entry.truncated) {
      if (!entry.full) entry.full = splitClassifiedLines(patchText);
      return entry.full;
    }
    return entry.preview;
  }

  function diffKey(df: DiffFile, idx: number): string {
    return `${df.path}:${idx}`;
  }

  const filteredPRs = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = prs.filter((pr) => {
      if (hideDrafts && pr.draft) return false;
      if (filterAccountId && pr.accountId !== filterAccountId) return false;
      if (filterCI !== 'all') {
        const st = pr.ciStatus.toLowerCase();
        if (filterCI === 'failed') {
          if (st !== 'failed' && st !== 'failure' && st !== 'error') return false;
        } else if (filterCI === 'pending') {
          if (st !== 'pending' && st !== 'running' && st !== 'queued') return false;
        } else if (filterCI === 'success') {
          if (st !== 'success' && st !== 'passed') return false;
        }
      }
      if (!q) return true;
      return (
        pr.title.toLowerCase().includes(q) ||
        pr.repo.toLowerCase().includes(q) ||
        pr.author.toLowerCase().includes(q) ||
        pr.headBranch.toLowerCase().includes(q) ||
        String(pr.number).includes(q)
      );
    });
    if (sortBy === 'title') {
      return [...list].sort((a, b) => a.title.localeCompare(b.title));
    }
    return [...list].sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
  });

  const indexedFilteredDiffs = $derived.by(() => {
    const q = diffFilter.trim().toLowerCase();
    const out: Array<{ df: DiffFile; key: string; counts: { adds: number; dels: number } }> = [];
    diffs.forEach((df, idx) => {
      if (!q || df.path.toLowerCase().includes(q)) {
        out.push({ df, key: diffKey(df, idx), counts: diffCounts(df) });
      }
    });
    return out;
  });

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('reviews', 'ok', okMsg);
    } else {
      onLog('reviews', 'warn', 'Clipboard write failed — copy manually.');
    }
  }

  function resetForm() {
    editingAcctId = '';
    provider = 'github';
    label = '';
    baseUrl = 'https://api.github.com';
    pat = '';
    formErr = '';
  }

  function startEditAccount(a: GitAccount) {
    editingAcctId = a.id;
    provider = a.provider === 'gitlab' ? 'gitlab' : 'github';
    label = a.label;
    baseUrl = a.baseUrl;
    pat = '';
    formErr = '';
    formOpen = true;
    queueMicrotask(() => labelInputEl?.focus());
  }

  async function refresh(force = false) {
    loadingAccounts = true;
    errMsg = '';
    try {
      const [nextAccounts, nextProviders] = await Promise.all([
        cachedFetch('reviews:accounts', 45_000, () => reviewsApi.listGitAccounts(), force),
        cachedFetch('reviews:providers', 60_000, () => reviewsApi.registeredGitProviders(), false),
      ]);
      accounts = nextAccounts;
      if (nextProviders.length > 0) providers = nextProviders;
      if (filterAccountId && !nextAccounts.some((a) => a.id === filterAccountId)) {
        filterAccountId = '';
      }
      if (nextAccounts.length === 0) {
        prsSeq++;
        prs = [];
        closeDiff();
        formOpen = true;
      } else {
        await loadPRs(prPage);
      }
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', errMsg);
    } finally {
      loadingAccounts = false;
    }
  }

  async function loadPRs(page = 1) {
    if (accounts.length === 0) {
      prs = [];
      closeDiff();
      return;
    }
    const seq = ++prsSeq;
    const reqScope = scope;
    const targetPage = Math.max(1, page);
    prPage = targetPage;
    loadingPRs = true;
    errMsg = '';
    try {
      const batch = await reviewsApi.listPullRequestsDetailed(reqScope, targetPage);
      if (seq !== prsSeq) return;
      prs = batch.items ?? [];
      if (batch.errors && batch.errors.length > 0) {
        errMsg = batch.errors.join(' · ');
      }
    } catch (err) {
      if (seq !== prsSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === prsSeq) loadingPRs = false;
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
    formErr = '';
    const cleanLabel = label.trim();
    const cleanURL = baseUrl.trim();
    const token = pat.trim();
    if (!cleanLabel) {
      formErr = 'Enter an account label.';
      return;
    }
    if (!editingAcctId && !token) {
      formErr = 'Enter a read-only personal access token.';
      return;
    }
    if (!isAllowedGitBaseURL(cleanURL)) {
      formErr = 'Base URL must use https:// (http:// is allowed only for 127.0.0.1, ::1, or localhost).';
      return;
    }
    try {
      await reviewsApi.saveGitAccount(
        { id: editingAcctId || '', provider, label: cleanLabel, baseUrl: cleanURL, enabled: true },
        token,
      );
      invalidateCache('reviews:accounts');
      onLog(
        'reviews',
        'ok',
        editingAcctId
          ? `updated ${provider} account "${cleanLabel}"${token ? ' (PAT rotated)' : ''}`
          : `connected ${provider} PAT via Windows Credential Manager`,
      );
      resetForm();
      formOpen = false;
      await refresh(true);
    } catch (err) {
      formErr = String(err);
    } finally {
      pat = '';
    }
  }

  async function viewDiff(pr: PullRequest) {
    const seq = ++diffSeq;
    selectedPR = pr;
    diffs = [];
    diffFilter = '';
    expandedDiffs = {};
    fullPatchDiffs = {};
    loadingDiff = true;
    errMsg = '';
    await tick();
    diffPanelEl?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    try {
      const next = await reviewsApi.getPullRequestDiff(pr.accountId, pr.repo, pr.number);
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
    diffFilter = '';
    expandedDiffs = {};
    fullPatchDiffs = {};
    loadingDiff = false;
  }

  function setAllDiffs(expanded: boolean) {
    const next: Record<string, boolean> = {};
    for (const item of indexedFilteredDiffs) {
      next[item.key] = expanded;
    }
    expandedDiffs = next;
  }

  async function performCheckout(pr: PullRequest, match: Site) {
    checkingOutId = pr.id;
    errMsg = '';
    try {
      await reviewsApi.checkoutBranch(match.path, pr.headBranch);
      onLog('reviews', 'ok', `checked out ${pr.headBranch} in ${match.domain}`);
      onSitesChanged?.();
    } catch (err) {
      errMsg = `Checkout failed for ${match.domain}: ${String(err)}`;
      onLog('reviews', 'err', errMsg);
    } finally {
      checkingOutId = '';
    }
  }

  function requestCheckout(pr: PullRequest) {
    const match = matchedSiteByPR.get(pr.id) ?? null;
    if (!match) {
      errMsg = `No local site matched remote ${pr.repo}.`;
      onLog('reviews', 'warn', errMsg);
      return;
    }
    if (match.git.dirty > 0) {
      dirtyCheckoutTarget = { pr, site: match };
      return;
    }
    void performCheckout(pr, match);
  }

  async function openInBrowser(pr: PullRequest) {
    if (!pr.webUrl) return;
    try {
      await coreApi.openURL(pr.webUrl);
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', errMsg);
    }
  }

  async function confirmRemoveAccount() {
    const tgt = removeTarget;
    removeTarget = null;
    if (!tgt) return;
    try {
      await reviewsApi.deleteGitAccount(tgt.id);
      invalidateCache('reviews:accounts');
      if (editingAcctId === tgt.id) resetForm();
      prs = prs.filter((p) => p.accountId !== tgt.id);
      if (selectedPR?.accountId === tgt.id) closeDiff();
      onLog('reviews', 'ok', `removed ${tgt.label}`);
      await refresh(true);
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', String(err));
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && selectedPR && !removeTarget && !dirtyCheckoutTarget) {
      closeDiff();
    }
  }

  onMount(() => {
    void refresh(false);
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="page-head">
  <div>
    <h1>Reviews</h1>
    <p class="page-sub">
      Read-only GitHub and GitLab (incl. self-hosted) PR/MR inbox using PATs stored in Windows Credential Manager.
    </p>
  </div>
  <div class="actions">
    <div class="seg" role="group" aria-label="Pull request scope">
      <button
        class="btn {scope === 'authored' ? 'btn-primary' : ''}"
        type="button"
        aria-pressed={scope === 'authored'}
        disabled={loadingPRs}
        onclick={() => {
          scope = 'authored';
          void loadPRs();
        }}
      >
        Authored
      </button>
      <button
        class="btn {scope === 'review' ? 'btn-primary' : ''}"
        type="button"
        aria-pressed={scope === 'review'}
        disabled={loadingPRs}
        onclick={() => {
          scope = 'review';
          void loadPRs();
        }}
      >
        Awaiting review
      </button>
    </div>
    <button class="btn" type="button" disabled={loadingAccounts || loadingPRs} onclick={() => refresh(true)}>
      {loadingAccounts || loadingPRs ? 'Refreshing…' : 'Refresh'}
    </button>
  </div>
</div>

{#if errMsg}
  <div class="err-box" role="alert">{errMsg}</div>
{/if}

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>PAT accounts ({accounts.length})</span>
      {#if accounts.length > 0}
        <button
          class="btn btn-sm"
          type="button"
          onclick={() => {
            if (formOpen && editingAcctId) resetForm();
            formOpen = !formOpen;
          }}
        >
          {formOpen ? 'Hide form' : '+ Add account'}
        </button>
      {:else}
        <span class="mono muted">Read-only scopes</span>
      {/if}
    </div>
    <div class="panel-body stack">
      {#if loadingAccounts && accounts.length === 0}
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      {:else}
        {#each accounts as a (a.id)}
          <div class="acct-row">
            <div class="row-text">
              <strong>{a.label}</strong>
              <div class="mono muted row-sub">{a.provider} ({a.baseUrl})</div>
            </div>
            <div class="row-btns">
              <button class="btn btn-sm" type="button" onclick={() => startEditAccount(a)}>Edit / PAT</button>
              <button class="btn btn-sm btn-danger" type="button" onclick={() => (removeTarget = a)}>Remove</button>
            </div>
          </div>
        {/each}
      {/if}

      {#if formOpen || accounts.length === 0}
        <form
          class="stack form-box"
          class:has-divider={accounts.length > 0}
          onsubmit={(e) => {
            e.preventDefault();
            void saveAccount();
          }}
        >
          <div class="form-title">
            <span>{editingAcctId ? 'Edit account / rotate PAT' : 'Connect PAT account'}</span>
            {#if editingAcctId}
              <button class="btn btn-sm" type="button" onclick={resetForm}>Cancel edit</button>
            {/if}
          </div>
          <label class="field">
            <span>Provider</span>
            <select
              bind:value={provider}
              onchange={() => {
                if (!editingAcctId) {
                  baseUrl = provider === 'gitlab' ? 'https://gitlab.com' : 'https://api.github.com';
                }
              }}
            >
              {#each providers as p (p)}
                <option value={p}>{p === 'github' ? 'GitHub' : p === 'gitlab' ? 'GitLab (or self-hosted)' : p}</option>
              {/each}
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
            <div style="display:flex;gap:6px;">
              <input
                style="flex:1;"
                type={showPAT ? 'text' : 'password'}
                autocomplete="new-password"
                placeholder={editingAcctId
                  ? 'Leave blank to keep current PAT'
                  : provider === 'gitlab'
                    ? 'read_api'
                    : 'Pull requests: read'}
                bind:value={pat}
              />
              <button class="btn btn-sm" type="button" onclick={() => (showPAT = !showPAT)}>
                {showPAT ? 'Hide' : 'Show'}
              </button>
            </div>
            <span class="muted hint">
              Required scope: {provider === 'gitlab' ? 'read_api' : 'Pull requests: read'} (stored in Credential Manager).
            </span>
          </label>
          {#if formErr}<div class="err-inline" role="alert">{formErr}</div>{/if}
          <button class="btn btn-primary" type="submit">
            {editingAcctId ? 'Save account' : 'Add PAT account'}
          </button>
        </form>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>
        Open PRs / MRs ({filteredPRs.length}{prs.length !== filteredPRs.length ? ` / ${prs.length}` : ''}) · p.{prPage}
      </span>
      <div class="actions">
        <button
          class="btn btn-sm"
          type="button"
          disabled={loadingPRs || prPage <= 1}
          onclick={() => void loadPRs(prPage - 1)}
        >
          Prev
        </button>
        <button
          class="btn btn-sm"
          type="button"
          disabled={loadingPRs || prs.length === 0}
          onclick={() => void loadPRs(prPage + 1)}
        >
          Next
        </button>
        <span class="mono muted">ETag cached</span>
      </div>
    </div>
    <div class="panel-body stack">
      {#if prs.length > 0}
        <div class="filter-bar">
          <input
            class="filter-in"
            type="text"
            aria-label="Search pull requests"
            placeholder="Search title, repo, author, branch…"
            bind:value={searchQuery}
          />
          {#if accounts.length > 1}
            <select aria-label="Filter by account" bind:value={filterAccountId}>
              <option value="">All accounts</option>
              {#each accounts as a (a.id)}
                <option value={a.id}>{a.label}</option>
              {/each}
            </select>
          {/if}
          <select aria-label="Filter by CI status" bind:value={filterCI}>
            <option value="all">All CI</option>
            <option value="success">Success</option>
            <option value="pending">Pending</option>
            <option value="failed">Failed</option>
          </select>
          <select aria-label="Sort pull requests" bind:value={sortBy}>
            <option value="updated">Sort: Updated</option>
            <option value="title">Sort: Title</option>
          </select>
          <label style="display:inline-flex;align-items:center;gap:4px;font-size:0.8571rem;">
            <input type="checkbox" bind:checked={hideDrafts} />
            <span>Hide drafts</span>
          </label>
        </div>
      {/if}

      {#if loadingPRs && prs.length === 0}
        <div class="skel pr-skel"></div>
        <div class="skel pr-skel"></div>
        <div class="skel pr-skel"></div>
      {:else if prs.length === 0}
        <div class="empty-state">
          <p>
            {accounts.length === 0
              ? 'Connect a read-only GitHub or GitLab PAT to load open pull/merge requests.'
              : 'No open pull/merge requests found for this scope.'}
          </p>
          {#if accounts.length === 0}
            <button
              class="btn btn-sm"
              type="button"
              onclick={() => {
                formOpen = true;
                queueMicrotask(() => labelInputEl?.focus());
              }}
            >
              Add PAT account
            </button>
          {:else}
            <button class="btn btn-sm" type="button" disabled={loadingPRs} onclick={() => refresh(true)}>
              Refresh
            </button>
          {/if}
        </div>
      {:else if filteredPRs.length === 0}
        <div class="empty-state">
          <p>No pull/merge requests match your current filters.</p>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => {
              searchQuery = '';
              filterAccountId = '';
              filterCI = 'all';
              hideDrafts = false;
            }}
          >
            Clear filters
          </button>
        </div>
      {:else}
        {#each filteredPRs as pr (pr.id)}
          {@const matchedSite = matchedSiteByPR.get(pr.id) ?? null}
          <div class="pr-row" class:sel={selectedPR?.id === pr.id}>
            <div class="row-text">
              <div class="pr-title-row">
                <strong>{pr.title}</strong>
                {#if pr.draft}<span class="badge warn">DRAFT</span>{/if}
                <span class="badge off">{pr.provider}</span>
                {#if matchedSite}
                  <span class="badge {matchedSite.git.dirty > 0 ? 'warn' : 'ok'}" title={matchedSite.path}>
                    {matchedSite.domain}{matchedSite.git.dirty > 0 ? ` (${matchedSite.git.dirty} dirty)` : ''}
                  </span>
                {/if}
              </div>
              <div class="mono muted row-sub">
                {pr.repo} #{pr.number} · {pr.author}
                {#if pr.headBranch}
                  · {pr.headBranch}{pr.baseBranch ? ` → ${pr.baseBranch}` : ''}
                {/if}
                {#if pr.updatedAt}
                  · {formatRelativeTime(pr.updatedAt)}
                {/if}
              </div>
            </div>
            <div class="actions">
              <span class="badge {ciBadgeTone(pr.ciStatus)}">{pr.ciStatus || 'unknown'}</span>
              {#if pr.webUrl}
                <button class="btn btn-sm" type="button" onclick={() => void safeCopy(pr.webUrl, 'Copied PR URL')}>
                  Copy URL
                </button>
                <button class="btn btn-sm" type="button" onclick={() => openInBrowser(pr)}>Open</button>
              {/if}
              {#if pr.headBranch}
                <button class="btn btn-sm" type="button" onclick={() => void safeCopy(pr.headBranch, 'Copied branch')}>
                  Copy branch
                </button>
              {/if}
              <button class="btn btn-sm" type="button" onclick={() => viewDiff(pr)}>Diff</button>
              {#if pr.headBranch}
                <button
                  class="btn btn-sm"
                  type="button"
                  disabled={!matchedSite || checkingOutId === pr.id}
                  title={matchedSite
                    ? `Checkout ${pr.headBranch} in ${matchedSite.domain}`
                    : `No local site matches ${pr.repo}`}
                  onclick={() => requestCheckout(pr)}
                >
                  {checkingOutId === pr.id ? 'Checking out…' : 'Checkout'}
                </button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>
</div>

{#if selectedPR}
  <section class="panel" bind:this={diffPanelEl} aria-label="Pull request diff">
    <div class="panel-head diff-head">
      <span style="min-width:0;overflow-wrap:anywhere;">
        Diff — {selectedPR.repo} #{selectedPR.number} ({indexedFilteredDiffs.length}{indexedFilteredDiffs.length !==
        diffs.length
          ? ` / ${diffs.length}`
          : ''} files)
      </span>
      <div class="actions">
        {#if diffs.length > 0}
          <input
            class="diff-filter"
            type="text"
            aria-label="Filter diff files"
            placeholder="Filter files…"
            bind:value={diffFilter}
          />
          <button class="btn btn-sm" type="button" onclick={() => setAllDiffs(true)}>Expand all</button>
          <button class="btn btn-sm" type="button" onclick={() => setAllDiffs(false)}>Collapse all</button>
        {/if}
        <button class="btn btn-sm" type="button" onclick={closeDiff}>Close</button>
      </div>
    </div>
    <div class="diff-list">
      {#if loadingDiff}
        <div style="padding:12px 14px;display:flex;flex-direction:column;gap:8px;">
          <div class="skel row-skel"></div>
          <div class="skel row-skel"></div>
        </div>
      {:else if diffs.length === 0}
        <div class="muted" style="padding:12px 14px;">No file diffs returned.</div>
      {:else if indexedFilteredDiffs.length === 0}
        <div class="muted" style="padding:12px 14px;">No files match "{diffFilter}".</div>
      {:else}
        {#each indexedFilteredDiffs as { df, key, counts } (key)}
          {@const isExpanded = Boolean(expandedDiffs[key])}
          {@const patchText = df.patch || ''}
          {@const showFull = Boolean(fullPatchDiffs[key])}
          {@const isTrunc = patchText.length > PATCH_PREVIEW_LIMIT && !showFull}
          <div class="diff-file">
            <div class="file-head">
              <button
                class="mono file-name"
                type="button"
                aria-expanded={isExpanded}
                onclick={() => {
                  expandedDiffs = { ...expandedDiffs, [key]: !isExpanded };
                }}
              >
                <span class="file-path" title={df.path}>{df.path}</span>
                <span class="file-counts">
                  <span class="add-cnt">+{counts.adds}</span>
                  <span class="del-cnt">-{counts.dels}</span>
                  <span class="muted">{isExpanded ? 'Hide' : 'Show'}</span>
                </span>
              </button>
              <div class="file-actions">
                <button class="btn btn-sm" type="button" onclick={() => safeCopy(df.path, 'Copied file path')}>
                  Copy path
                </button>
                {#if patchText}
                  <button class="btn btn-sm" type="button" onclick={() => safeCopy(patchText, 'Copied file patch')}>
                    Copy patch
                  </button>
                {/if}
              </div>
            </div>
            {#if isExpanded}
              {#if !patchText}
                <div class="muted" style="padding:12px 14px;background:var(--bg-deep);font-size:0.8571rem;">
                  (binary or empty diff)
                </div>
              {:else}
                <div class="patch" role="region" aria-label={`Patch for ${df.path}`}>
                  {#each getPatchLines(df, showFull) as { line, kind }, lIdx (lIdx)}
                    <div class="diff-line {kind}">{line || ' '}</div>
                  {/each}
                  {#if isTrunc}
                    <div class="diff-line hunk">
                      … (truncated at 32 KiB of {patchText.length} chars)
                    </div>
                  {/if}
                </div>
                {#if patchText.length > PATCH_PREVIEW_LIMIT}
                  <div class="patch-actions">
                    <button
                      class="btn btn-sm"
                      type="button"
                      onclick={() => {
                        fullPatchDiffs = { ...fullPatchDiffs, [key]: !fullPatchDiffs[key] };
                      }}
                    >
                      {fullPatchDiffs[key]
                        ? 'Show 32 KiB preview'
                        : `Show full patch (${Math.ceil(patchText.length / 1024)} KiB)`}
                    </button>
                  </div>
                {/if}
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
  onConfirm={confirmRemoveAccount}
/>

<ConfirmModal
  open={dirtyCheckoutTarget !== null}
  title={`Uncommitted changes in ${dirtyCheckoutTarget?.site.domain ?? ''}`}
  message={`"${dirtyCheckoutTarget?.site.domain ?? ''}" has ${dirtyCheckoutTarget?.site.git.dirty ?? 0} uncommitted change(s). Still fetch and checkout "${dirtyCheckoutTarget?.pr.headBranch ?? ''}"?`}
  confirmLabel="Checkout anyway"
  danger={true}
  onCancel={() => (dirtyCheckoutTarget = null)}
  onConfirm={() => {
    const tgt = dirtyCheckoutTarget;
    dirtyCheckoutTarget = null;
    if (tgt) void performCheckout(tgt.pr, tgt.site);
  }}
/>

<style>
  .split-2 {
    display: grid;
    grid-template-columns: 330px minmax(0, 1fr);
    gap: 16px;
    align-items: start;
  }
  .seg {
    display: inline-flex;
    gap: 6px;
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    padding: var(--panel-pad);
  }
  .form-box.has-divider {
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  .form-title {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .hint {
    font-size: 0.7857rem;
  }
  input,
  select {
    min-width: 0;
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  .filter-bar {
    display: flex;
    gap: var(--control-gap);
    flex-wrap: wrap;
  }
  .filter-in {
    flex: 1;
    min-width: 180px;
    padding: 6px 10px;
    font-size: 0.8571rem;
  }
  .diff-filter {
    padding: 4px 8px;
    font-size: 0.8571rem;
    width: 160px;
  }
  .row-skel {
    height: 44px;
    width: 100%;
  }
  .pr-skel {
    height: 60px;
    width: 100%;
  }
  .acct-row,
  .pr-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    min-width: 0;
  }
  .pr-row.sel {
    border-color: var(--accent);
    background: var(--accent-bg);
  }
  .row-text {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .row-sub {
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .row-btns {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .pr-title-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .diff-head {
    flex-wrap: wrap;
  }
  .diff-list {
    max-height: 420px;
    overflow-y: auto;
  }
  .diff-file {
    border-bottom: 1px solid var(--border);
  }
  .file-head {
    display: flex;
    align-items: center;
    gap: 8px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    padding-right: 10px;
    flex-wrap: wrap;
  }
  .file-name {
    flex: 1;
    min-width: 0;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 8px 14px;
    border: none;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    color: var(--text);
  }
  .file-path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .file-counts {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    font-weight: 500;
    flex: none;
    white-space: nowrap;
  }
  .add-cnt {
    color: var(--teal);
  }
  .del-cnt {
    color: var(--red);
  }
  .file-actions {
    display: flex;
    gap: 6px;
    flex: none;
  }
  .patch {
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    overflow-x: auto;
    padding: 6px 0;
  }
  .diff-line {
    padding: 0 14px;
    white-space: pre;
    line-height: 1.5;
  }
  .diff-line.add {
    background: var(--teal-bg);
    color: var(--teal);
  }
  .diff-line.del {
    background: var(--red-bg);
    color: var(--red);
  }
  .diff-line.hunk {
    color: var(--muted);
    background: var(--surface);
  }
  .diff-line.meta {
    color: var(--muted);
    font-weight: 600;
  }
  .patch-actions {
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border);
  }
  .err-inline {
    font-size: 0.8571rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .err-box {
    padding: 10px 14px;
    border-radius: 5px;
    background: var(--red-bg);
    color: var(--red);
    border: 1px solid var(--red-border);
    overflow-wrap: anywhere;
  }
  @media (max-width: 1080px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
