<script lang="ts">
  interface Props {
    size?: number;
  }

  let { size = 18 }: Props = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width="1.75"
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  <rect x="3" y="3" width="18" height="6" rx="1.5" />
  <line x1="7" y1="6" x2="7.01" y2="6" />
  <path d="M12 9v4" />
  <path d="M6 16h12" />
  <circle cx="6" cy="16" r="2" />
  <circle cx="12" cy="16" r="2" />
  <circle cx="18" cy="16" r="2" />
</svg>
