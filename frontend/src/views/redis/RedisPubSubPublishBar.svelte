<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { redisApi } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    conn: DBConnection;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
    onError: (msg: string) => void;
  }

  let { conn, onLog, onGuardMutation, onError }: Props = $props();

  let channel = $state('events:local');
  let payload = $state('{"ping":true}');
  let sending = $state(false);
  let lastNotice = $state('');

  function requestPublish() {
    if (conn.readOnly || !channel.trim() || sending) return;
    const connId = conn.id;
    const ch = channel.trim();
    const msg = payload;
    onGuardMutation(
      `Publish to "${ch}"?`,
      `Run PUBLISH on "${ch}" on "${conn.label}" [${conn.env}]?`,
      'Publish',
      async (confirmProd) => {
        sending = true;
        lastNotice = '';
        onError('');
        try {
          const count = await redisApi.redisPublish(connId, ch, msg, confirmProd);
          lastNotice = `Sent to ${count} subscriber${count === 1 ? '' : 's'}`;
          onLog('redis', 'ok', `PUBLISH ${ch} -> ${count} subscriber(s)`);
        } catch (err) {
          onError(String(err));
        } finally {
          sending = false;
        }
      },
    );
  }
</script>

<form
  class="pub-bar"
  onsubmit={(e) => {
    e.preventDefault();
    requestPublish();
  }}
>
  <input
    class="ui-input mono ch-in"
    aria-label="Publish channel"
    placeholder="Channel"
    bind:value={channel}
    disabled={sending}
  />
  <input
    class="ui-input mono flex-1 msg-in"
    aria-label="Publish payload"
    placeholder="Message payload…"
    bind:value={payload}
    disabled={sending}
  />
  <UiButton size="sm" type="submit" icon="send" disabled={!channel.trim() || sending} loading={sending}>
    Publish
  </UiButton>
  {#if lastNotice}
    <span class="mono muted pub-note">{lastNotice}</span>
  {/if}
</form>

<style>
  .pub-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .ch-in {
    width: 150px;
    flex: none;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .msg-in {
    min-width: 160px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .pub-note {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
</style>
