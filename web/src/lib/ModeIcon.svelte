<script lang="ts">
  export let kind: 'chat' | 'tasks' = 'chat';
</script>

{#if kind === 'chat'}
  <svg viewBox="0 0 24 24" aria-hidden="true">
    <path d="M20 11.5a7.5 7.5 0 0 1-10.8 6.75L4 20l1.72-4.45A7.5 7.5 0 1 1 20 11.5Z" />
    <path d="M8.25 11.5h.01M12 11.5h.01M15.75 11.5h.01" />
  </svg>
{:else}
  <svg viewBox="0 0 24 24" aria-hidden="true">
    <rect x="4.25" y="3.75" width="15.5" height="16.5" rx="3" />
    <path d="m7.75 9 1.35 1.35L11.5 8M13.75 9.25h2.75m-8.75 5.5 1.35 1.35 2.4-2.35m2.25 1.25h2.75" />
  </svg>
{/if}
