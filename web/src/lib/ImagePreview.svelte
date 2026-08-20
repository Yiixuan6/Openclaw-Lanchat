<script lang="ts">
  export let src = '';
  export let name = '';
  export let downloadURL = '';
  export let close: () => void = () => undefined;

  let loaded = false;
  let failed = false;
  let previousSource = '';

  $: if (src !== previousSource) {
    previousSource = src;
    loaded = false;
    failed = false;
  }

  function handleKeydown(event: KeyboardEvent) {
    if (event.key === 'Escape') close();
  }

  function handleBackdropClick(event: MouseEvent) {
    if (event.target === event.currentTarget) close();
  }
</script>

<svelte:window onkeydown={handleKeydown} />

<div class="image-preview-backdrop" role="presentation" onclick={handleBackdropClick}>
  <div class="image-preview-dialog" role="dialog" aria-modal="true" aria-label={`预览 ${name}`} tabindex="-1">
    <header class="image-preview-header">
      <div class="image-preview-title">
        <span class="image-preview-badge" aria-hidden="true">
          <svg viewBox="0 0 24 24"><path d="M4 5.5A1.5 1.5 0 0 1 5.5 4h13A1.5 1.5 0 0 1 20 5.5v13a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18.5v-13Z"/><circle cx="9" cy="9" r="1.7"/><path d="m5 17 4.2-4.2 3.1 3.1 2.1-2.1L19 18"/></svg>
        </span>
        <span class="image-preview-name"><small>图片预览</small><strong>{name}</strong></span>
      </div>
      <div class="image-preview-actions">
        {#if downloadURL}<a class="image-preview-download" href={downloadURL} download><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v11m0 0 4-4m-4 4-4-4M5 19h14"/></svg><span>下载原图</span></a>{/if}
        <button class="image-preview-close" type="button" onclick={close} aria-label="关闭图片预览"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg></button>
      </div>
    </header>
    <div class="image-preview-canvas">
      {#if !loaded && !failed}
        <div class="image-preview-state"><p>正在读取图片…</p></div>
      {/if}
      {#if failed}
        <div class="image-preview-state" role="alert">
          <p><strong>当前浏览器无法预览此图片</strong></p>
          <small>可以下载后使用本机图片工具查看。图片地址仅指向本站受控接口。</small>
        </div>
      {:else}
        <img src={src} alt={name} onload={() => (loaded = true)} onerror={() => (failed = true)} />
      {/if}
    </div>
  </div>
</div>
