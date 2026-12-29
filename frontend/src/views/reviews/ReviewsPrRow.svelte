<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { PullRequest, Site } from '../../lib/types';
  import { ciDotTone, formatRelativeTime } from './reviewsHelpers';

  interface Props {
    pr: PullRequest;
    matchedSite: Site | null;
    menuItems: UiMenuItem[];
    selected: boolean;
    checkingOut: boolean;
    onOpenInBrowser: (pr: PullRequest) => void;
    onRequestCheckout: (pr: PullRequest) => void;
    onViewDiff: (pr: PullRequest) => void;
  }

  let { pr, matchedSite, menuItems, selected, checkingOut, onOpenInBrowser, onRequestCheckout, onViewDiff }: Props =
    $props();
</script>

<div class={['list-row pr-row', { 'sel-row': selected }]}>
  <div class="list-row-main">
    <div class="pr-title-line">
      <span class="pr-title truncate">{pr.title}</span>
      {#if pr.draft}
        <span class="pr-flag">Draft</span>
      {/if}
      {#if matchedSite}
        <span
          class="site-match"
          title={matchedSite.git.dirty > 0 ? `${matchedSite.path} (${matchedSite.git.dirty} dirty)` : matchedSite.path}
        >
          <UiStatusDot tone={matchedSite.git.dirty > 0 ? 'warn' : 'ok'} label={matchedSite.domain} mono />
        </span>
      {/if}
    </div>
    <div class="list-row-sub pr-meta">
      <span class="mono">{pr.repo}#{pr.number}</span>
      <span class="meta-dot">·</span>
      <span>{pr.author}</span>
      {#if pr.headBranch}
        <span class="meta-dot">·</span>
        <span class="mono truncate">{pr.headBranch}{pr.baseBranch ? ` → ${pr.baseBranch}` : ''}</span>
      {/if}
      {#if pr.updatedAt}
        <span class="meta-dot">·</span>
        <span>{formatRelativeTime(pr.updatedAt)}</span>
      {/if}
    </div>
  </div>
  <div class="pr-actions">
    <UiStatusDot tone={ciDotTone(pr.ciStatus)} label={pr.ciStatus || 'unknown'} />
    <div class="row-hover-actions">
      {#if pr.webUrl}
        <UiButton
          variant="icon"
          size="sm"
          icon="external"
          ariaLabel="Open {pr.repo}#{pr.number} in browser"
          title="Open in browser"
          onclick={() => onOpenInBrowser(pr)}
        />
      {/if}
      {#if pr.headBranch}
        <UiButton
          size="sm"
          variant="ghost"
          icon="git-branch"
          disabled={!matchedSite || checkingOut}
          title={matchedSite
            ? `Checkout ${pr.headBranch} in ${matchedSite.domain}`
            : `No local site matches ${pr.repo}`}
          onclick={() => onRequestCheckout(pr)}
        >
          {checkingOut ? 'Checking out…' : 'Checkout'}
        </UiButton>
      {/if}
      {#if menuItems.length > 0}
        <UiDropdownMenu
          align="end"
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          ariaLabel="More actions for {pr.repo}#{pr.number}"
          items={menuItems}
        />
      {/if}
    </div>
    <UiButton size="sm" onclick={() => onViewDiff(pr)}>Diff</UiButton>
  </div>
</div>

<style>
  .pr-row {
    padding: var(--list-row-pad);
    gap: 12px;
  }
  .pr-title-line {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .pr-title {
    font-weight: 600;
    color: var(--text);
    min-width: 0;
  }
  .pr-flag {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-xs);
    padding: 0 5px;
    flex: none;
  }
  .site-match {
    display: inline-flex;
    flex: none;
  }
  .pr-meta {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }
  .meta-dot {
    color: var(--border-strong);
    flex: none;
  }
  .pr-actions {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: none;
  }
</style>
