<script lang="ts">
  import { renderMarkdown } from './markdown';

  export let content = '';
  $: rendered = renderMarkdown(content);
</script>

<div class="markdown-body">{@html rendered}</div>
