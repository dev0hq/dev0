<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { ReviewComment } from '../../lib/types';
  import type { CheckAnnotation } from '../../modules/reviews/api';

  interface ParsedDiffLine {
    idx: number;
    kind: 'hunk' | 'add' | 'del' | 'ctx' | 'meta';
    oldLine: number | null;
    newLine: number | null;
    text: string;
  }

  interface Props {
    path: string;
    patch: string;
    inlineComments: ReviewComment[];
    annotations?: CheckAnnotation[];
    canInlineComment: boolean;
    canResolveThreads?: boolean;
    inlineBusy: boolean;
    resolvedIds?: Record<string, boolean>;
    onSubmitInlineComment: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => Promise<boolean>;
    onQueueDraftComment?: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => void;
    onToggleResolved?: (threadId: string, resolved: boolean) => void;
  }

  let {
    path,
    patch,
    inlineComments,
    annotations = [],
    canInlineComment,
    canResolveThreads = false,
    inlineBusy,
    resolvedIds = {},
    onSubmitInlineComment,
    onQueueDraftComment,
    onToggleResolved,
  }: Props = $props();

  let composerKey = $state('');
  let composerLine = $state(0);
  let composerSide = $state<'RIGHT' | 'LEFT'>('RIGHT');
  let composerBody = $state('');
  let composerErr = $state('');

  const parsedLines = $derived.by<ParsedDiffLine[]>(() => {
    const rawLines = patch.replace(/\r\n/g, '\n').split('\n');
    const out: ParsedDiffLine[] = [];
    let oldNum = 0;
    let newNum = 0;
    const hunkRe = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

    for (let i = 0; i < rawLines.length; i++) {
      const line = rawLines[i];
      const m = hunkRe.exec(line);
      if (m) {
        oldNum = Number(m[1]);
        newNum = Number(m[2]);
        out.push({ idx: i, kind: 'hunk', oldLine: null, newLine: null, text: line });
        continue;
      }
      if (line.startsWith('+') && !line.startsWith('+++')) {
        out.push({ idx: i, kind: 'add', oldLine: null, newLine: newNum, text: line });
        newNum++;
      } else if (line.startsWith('-') && !line.startsWith('---')) {
        out.push({ idx: i, kind: 'del', oldLine: oldNum, newLine: null, text: line });
        oldNum++;
      } else if (
        line.startsWith('\\') ||
        line.startsWith('diff ') ||
        line.startsWith('---') ||
        line.startsWith('+++')
      ) {
        out.push({ idx: i, kind: 'meta', oldLine: null, newLine: null, text: line });
      } else if (oldNum > 0 || newNum > 0) {
        out.push({ idx: i, kind: 'ctx', oldLine: oldNum, newLine: newNum, text: line });
        oldNum++;
        newNum++;
      } else {
        out.push({ idx: i, kind: 'meta', oldLine: null, newLine: null, text: line });
      }
    }
    return out;
  });

  const commentsByAnchor = $derived.by(() => {
    const map = new Map<string, ReviewComment[]>();
    for (const c of inlineComments) {
      if (c.path !== path || !c.line) continue;
      const side = c.side === 'LEFT' ? 'LEFT' : 'RIGHT';
      const key = `${side}:${c.line}`;
      const list = map.get(key) ?? [];
      list.push(c);
      map.set(key, list);
    }
    return map;
  });

  const annotationsByLine = $derived.by(() => {
    const map = new Map<number, CheckAnnotation[]>();
    for (const a of annotations) {
      if (a.path !== path || !a.startLine) continue;
      const line = a.endLine >= a.startLine ? a.endLine : a.startLine;
      const list = map.get(line) ?? [];
      list.push(a);
      map.set(line, list);
    }
    return map;
  });

  function anchorForLine(l: ParsedDiffLine): { key: string; line: number; side: 'RIGHT' | 'LEFT' } | null {
    if (l.kind === 'del' && l.oldLine !== null) {
      return { key: `LEFT:${l.oldLine}`, line: l.oldLine, side: 'LEFT' };
    }
    if ((l.kind === 'add' || l.kind === 'ctx') && l.newLine !== null) {
      return { key: `RIGHT:${l.newLine}`, line: l.newLine, side: 'RIGHT' };
    }
    return null;
  }

  function openComposer(anchor: { key: string; line: number; side: 'RIGHT' | 'LEFT' }) {
    composerKey = anchor.key;
    composerLine = anchor.line;
    composerSide = anchor.side;
    composerBody = '';
    composerErr = '';
  }

  async function submitInline(e: SubmitEvent) {
    e.preventDefault();
    const trimmed = composerBody.trim();
    if (!trimmed) {
      composerErr = 'Enter a comment before posting.';
      return;
    }
    composerErr = '';
    const ok = await onSubmitInlineComment(path, composerLine, composerSide, trimmed);
    if (ok) {
      composerKey = '';
      composerBody = '';
    }
  }
</script>

<div class="patch-lines mono" role="region" aria-label={`Patch lines for ${path}`}>
  {#each parsedLines as l (l.idx)}
    {const anchor = $derived(anchorForLine(l))}
    {const lineComments = $derived(anchor ? (commentsByAnchor.get(anchor.key) ?? []) : [])}
    {const lineAnnotations = $derived(l.newLine !== null ? (annotationsByLine.get(l.newLine) ?? []) : [])}
    <div class="pl-row pl-{l.kind}">
      <span class="pl-gutter">
        {#if canInlineComment && anchor}
          <button
            type="button"
            class="pl-add-btn"
            aria-label={`Add inline comment on ${path} line ${anchor.line}`}
            title={`Comment on line ${anchor.line}`}
            onclick={() => openComposer(anchor)}
          >
            +
          </button>
        {/if}
      </span>
      <span class="pl-num">{l.oldLine ?? ''}</span>
      <span class="pl-num">{l.newLine ?? ''}</span>
      <span class="pl-code">{l.text || ' '}</span>
    </div>

    {#if lineAnnotations.length > 0}
      <div class="pl-annotations">
        {#each lineAnnotations as ann, aIdx (`${ann.checkName ?? ''}:${ann.startLine}:${aIdx}`)}
          <div class="pl-ann">
            <span class="badge {ann.level === 'failure' ? 'err' : ann.level === 'warning' ? 'warn' : ''}">
              {ann.level || 'notice'}
            </span>
            {#if ann.checkName}<strong class="mono">{ann.checkName}</strong>{/if}
            {#if ann.title}<span>{ann.title}:</span>{/if}
            <span class="pl-ann-msg">{ann.message}</span>
          </div>
        {/each}
      </div>
    {/if}

    {#if lineComments.length > 0}
      <div class="pl-thread">
        {#each lineComments as c (c.id)}
          {const tid = $derived(c.threadId || '')}
          {const isResolved = $derived(Boolean(tid && tid in resolvedIds ? resolvedIds[tid] : c.resolved))}
          <div class="pl-comment">
            <div class="pl-comment-head">
              <strong>@{c.author || 'reviewer'}</strong>
              <span class="muted">line {c.line}</span>
              {#if isResolved}
                <span class="badge ok">resolved</span>
              {/if}
              {#if onToggleResolved && canResolveThreads && tid}
                <UiButton size="sm" variant="ghost" onclick={() => onToggleResolved(tid, !isResolved)}>
                  {isResolved ? 'Unresolve' : 'Resolve'}
                </UiButton>
              {/if}
            </div>
            <div class="pl-comment-body">{c.body}</div>
          </div>
        {/each}
      </div>
    {/if}

    {#if anchor && composerKey === anchor.key}
      <form class="pl-composer" onsubmit={submitInline}>
        <div class="pl-composer-head">
          <span>Inline comment on {path}:{composerLine} ({composerSide})</span>
        </div>
        <textarea
          class="ui-textarea w-full"
          rows="3"
          aria-label={`Inline comment for ${path} line ${composerLine}`}
          placeholder="Write an inline review comment…"
          bind:value={composerBody}></textarea>
        {#if composerErr}
          <div class="field-error" role="alert">{composerErr}</div>
        {/if}
        <div class="row-gap-sm pl-composer-acts">
          <UiButton size="sm" variant="ghost" disabled={inlineBusy} onclick={() => (composerKey = '')}>Cancel</UiButton>
          {#if onQueueDraftComment}
            <UiButton
              size="sm"
              variant="ghost"
              disabled={inlineBusy}
              onclick={() => {
                const trimmed = composerBody.trim();
                if (!trimmed) {
                  composerErr = 'Enter a comment before adding to draft.';
                  return;
                }
                onQueueDraftComment(path, composerLine, composerSide, trimmed);
                composerKey = '';
                composerBody = '';
                composerErr = '';
              }}
            >
              Add to draft
            </UiButton>
          {/if}
          <UiButton size="sm" variant="primary" type="submit" loading={inlineBusy} disabled={inlineBusy}>
            Post inline comment
          </UiButton>
        </div>
      </form>
    {/if}
  {/each}
</div>

<style>
  .patch-lines {
    max-height: 480px;
    overflow: auto;
    font-size: 0.7857rem;
    line-height: 1.45;
    background: var(--bg-deep);
  }
  .pl-row {
    display: grid;
    grid-template-columns: 24px 40px 40px minmax(0, 1fr);
    align-items: start;
  }
  .pl-row:hover .pl-add-btn,
  .pl-add-btn:focus-visible {
    opacity: 1;
  }
  .pl-gutter {
    display: flex;
    justify-content: center;
    padding-top: 1px;
  }
  .pl-add-btn {
    width: 18px;
    height: 18px;
    border-radius: var(--radius-xs);
    background: var(--accent);
    color: var(--bg-deep);
    font-weight: 700;
    font-size: 0.7857rem;
    line-height: 1;
    opacity: 0;
  }
  .pl-num {
    padding: 0 6px 0 2px;
    text-align: right;
    color: var(--muted);
    user-select: none;
  }
  .pl-code {
    padding: 0 10px 0 6px;
    white-space: pre;
    color: var(--text);
  }
  .pl-hunk {
    background: var(--surface);
    color: var(--muted);
  }
  .pl-hunk .pl-code {
    color: var(--muted);
  }
  .pl-add {
    background: color-mix(in srgb, var(--teal) 12%, transparent);
  }
  .pl-del {
    background: color-mix(in srgb, var(--red) 12%, transparent);
  }
  .pl-thread {
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    padding: 6px 12px 6px 40px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-family: var(--font-ui);
  }
  .pl-comment-head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
  }
  .pl-comment-body {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .pl-composer {
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    padding: 8px 12px 10px 40px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-family: var(--font-ui);
  }
  .pl-composer-head {
    font-size: 0.7857rem;
    color: var(--muted);
    font-family: var(--font-mono);
  }
  .pl-composer-acts {
    justify-content: flex-end;
  }
  .pl-annotations {
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    padding: 5px 12px 5px 40px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-family: var(--font-ui);
  }
  .pl-ann {
    display: flex;
    align-items: baseline;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 0.7857rem;
  }
  .pl-ann-msg {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
</style>
