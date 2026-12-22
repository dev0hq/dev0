<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import {
    redisApi,
    type RedisConnection,
    type RedisModuleInfo,
    type RedisTelemetrySample,
  } from '../../modules/redis/api';
  import { formatRedisBytes } from './redisHelpers';

  interface Props {
    conn: RedisConnection;
    modules?: RedisModuleInfo[];
    onLog: (source: string, level: string, message: string) => void;
  }

  let { conn, modules = [], onLog }: Props = $props();

  let active = $state(false);
  let sample = $state.raw<RedisTelemetrySample | null>(null);
  let lastConnId = '';
  let offTelemetry: (() => void) | null = null;

  async function toggle() {
    if (active) {
      active = false;
      await redisApi.stopRedisTelemetry().catch(() => undefined);
      return;
    }
    try {
      await redisApi.startRedisTelemetry(conn.id);
      active = true;
    } catch (err) {
      onLog('redis', 'err', `Live telemetry failed: ${String(err)}`);
    }
  }

  $effect(() => {
    const id = conn.id;
    if (id !== lastConnId) {
      lastConnId = id;
      sample = null;
      if (active) {
        active = false;
        void redisApi.stopRedisTelemetry().catch(() => undefined);
      }
    }
  });

  onMount(() => {
    if (isDesktop('RedisAPI')) {
      offTelemetry = Events.On('redis:telemetry', (ev) => {
        const s = ev.data as RedisTelemetrySample | undefined;
        if (s && s.connId === conn.id) sample = s;
      });
    }
  });

  onDestroy(() => {
    offTelemetry?.();
    offTelemetry = null;
    if (active) void redisApi.stopRedisTelemetry().catch(() => undefined);
  });
</script>

<section class="tel-section">
  <div class="tel-head">
    <div class="row-gap">
      <strong class="tel-title">Live Telemetry (2s)</strong>
      {#if conn.protocol === 3}<span class="badge mono">RESP3</span>{/if}
      {#each modules as mod (mod.name)}
        <span class="badge mono">{mod.name}</span>
      {/each}
    </div>
    <UiButton size="sm" variant={active ? 'default' : 'ghost'} icon={active ? 'stop' : 'activity'} onclick={toggle}>
      {active ? 'Stop live' : 'Start live'}
    </UiButton>
  </div>
  {#if sample}
    <div class="tel-grid mono">
      <span>Mem: <strong>{formatRedisBytes(sample.usedMemoryBytes)}</strong></span>
      <span>Peak: <strong>{formatRedisBytes(sample.peakMemoryBytes)}</strong></span>
      <span>Ops/s: <strong>{sample.opsPerSec}</strong></span>
      <span>Clients: <strong>{sample.connectedClients}</strong></span>
      <span>Hit rate: <strong>{sample.hitRate.toFixed(1)}%</strong></span>
      <span>Keys: <strong>{sample.totalKeys}</strong></span>
    </div>
  {:else}
    <div class="muted tel-empty">
      {active ? 'Waiting for 2s MEMORY/INFO sample…' : 'Start live feed for 2s MEMORY & INFO telemetry.'}
    </div>
  {/if}
</section>

<style>
  .tel-section {
    border-bottom: 1px solid var(--border);
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .tel-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .tel-title {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .tel-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 18px;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .tel-empty {
    font-size: 0.8571rem;
  }
</style>
