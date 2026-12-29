<script lang="ts">
  interface Props {
    tone?: 'ok' | 'warn' | 'err' | 'off' | 'idle';
    label?: string;
    title?: string;
    mono?: boolean;
    pulse?: boolean;
  }

  let { tone = 'idle', label, title, mono = false, pulse = false }: Props = $props();
</script>

<span class="ui-status-wrap" title={title || label}>
  <span class={[`status-dot ${tone}`, { pulse: Boolean(pulse) }]} aria-hidden="true"></span>
  {#if label}
    <span class={['ui-status-label', { mono: Boolean(mono) }]}>{label}</span>
  {/if}
</span>

<style>
  .ui-status-wrap {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .ui-status-label {
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  @media (prefers-reduced-motion: no-preference) {
    @keyframes dotPulse {
      0%,
      100% {
        opacity: 1;
      }
      50% {
        opacity: 0.4;
      }
    }
    .status-dot.pulse {
      animation: dotPulse 1.2s ease-in-out infinite;
    }
  }
</style>
