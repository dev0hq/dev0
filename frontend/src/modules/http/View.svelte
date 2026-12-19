<script lang="ts">
  import HttpView from '../../views/HttpView.svelte';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';

  export interface HttpPrefillPayload {
    seq: number;
    method?: string;
    url?: string;
    headers?: Record<string, string> | string;
    body?: string;
  }

  let { ctx }: { ctx: ShellContext } = $props();
  const sites = $derived(ctx.getData<Site[]>('sites', []));
  let prefill = $state<HttpPrefillPayload | null>(null);
  let prefillSeq = 0;

  $effect(() => {
    const offPrefill = ctx.on('http:prefill', (payload) => {
      const data = (payload ?? {}) as {
        method?: string;
        url?: string;
        headers?: Record<string, string> | string;
        body?: string;
      };
      prefill = {
        seq: ++prefillSeq,
        method: data.method,
        url: data.url,
        headers: data.headers,
        body: data.body,
      };
    });
    return offPrefill;
  });
</script>

<HttpView {sites} {prefill} onLog={ctx.pushLog} />
