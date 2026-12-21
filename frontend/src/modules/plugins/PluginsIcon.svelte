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
  <path d="M12 2v4" />
  <path d="M8 6h8v4a4 4 0 0 1-8 0Z" />
  <path d="M12 14v8" />
  <path d="M9 18h6" />
</svg>
