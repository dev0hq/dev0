<script lang="ts">
  interface Props {
    size?: number;
    status?: 'ok' | 'warn' | 'err' | 'off';
    className?: string;
  }

  let { size = 20, status = 'ok', className = '' }: Props = $props();

  const dotColor = $derived(
    status === 'warn' ? '#e5a93b' : status === 'err' ? '#f0736f' : status === 'off' ? '#a2988a' : '#57b8a8',
  );
</script>

<svg class="brand-mark-svg {className}" width={size} height={size} viewBox="0 0 64 64" fill="none" aria-hidden="true">
  <rect x="2" y="2" width="60" height="60" rx="14" fill="#181613" stroke="#433d34" stroke-width="2" />
  <line x1="12" y1="14" x2="44" y2="14" stroke="#2f2b25" stroke-width="2.5" stroke-linecap="round" />
  <circle cx="51" cy="14" r="3" fill={dotColor} />
  <rect x="25" y="19" width="5" height="27" rx="2.5" fill="#e5a93b" />
  <circle cx="20.5" cy="37.5" r="6.5" stroke="#e5a93b" stroke-width="4.6" />
  <rect x="36" y="25" width="14" height="19.5" rx="7" stroke="#f2ede4" stroke-width="4.6" />
  <line x1="40" y1="38" x2="46" y2="31.5" stroke="#e5a93b" stroke-width="2.8" stroke-linecap="round" />
</svg>

<style>
  .brand-mark-svg {
    display: block;
    flex: none;
  }
</style>
