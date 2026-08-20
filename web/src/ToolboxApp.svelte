<script lang="ts">
  import { onMount } from 'svelte';
  import BrandMark from './lib/BrandMark.svelte';

  let legacyHost: HTMLDivElement;
  let loading = true;
  let loadError = '';
  let workerStatus: 'checking' | 'ok' | 'unavailable' = 'checking';

  const legacyScripts = [
    '/toolbox-legacy/lib/pdf.min.js',
    '/toolbox-legacy/lib/jszip.min.js',
    '/toolbox-legacy/lib/jspdf.umd.min.js',
    '/toolbox-legacy/js/pdf-renderer.js',
    '/toolbox-legacy/js/watermark.js',
    '/toolbox-legacy/js/page-processor.js',
    '/toolbox-legacy/js/pdf-to-word.js',
    '/toolbox-legacy/js/document-splitter.js',
    '/toolbox-legacy/js/download.js',
    '/toolbox-legacy/js/picture-cut.js',
    '/toolbox-legacy/js/number-tool.js',
    '/toolbox-legacy/js/markitdown-converter.js',
    '/toolbox-legacy/js/app.js',
  ];

  onMount(async () => {
    void checkWorker();
    try {
      const response = await fetch('/toolbox-legacy/index.html', {
        cache: 'no-store',
        credentials: 'same-origin',
      });
      if (!response.ok) {
        throw new Error(`界面资源加载失败 (${response.status})`);
      }
      const documentSource = await response.text();
      const parsed = new DOMParser().parseFromString(documentSource, 'text/html');

      parsed.querySelectorAll('script').forEach((node) => node.remove());
      parsed.querySelector('.topbar-brand')?.remove();
      parsed.querySelector('.md-url-section')?.remove();
      parsed.querySelectorAll('.md-format-chip').forEach((chip) => {
        if (chip.textContent?.trim().toUpperCase() === 'URL') chip.remove();
      });

      const wordTab = parsed.querySelector<HTMLElement>('[data-cat="word"] span');
      if (wordTab) wordTab.textContent = '文档转换';
      const markdownTab = parsed.querySelector<HTMLElement>('[data-cat="convert"] span');
      if (markdownTab) markdownTab.textContent = '转 Markdown';
      const emptyText = parsed.querySelector<HTMLElement>('#md-result-empty .md-empty-text');
      if (emptyText) emptyText.textContent = '上传本地文件开始转换';

      legacyHost.innerHTML = parsed.body.innerHTML;
      for (const source of legacyScripts) {
        await loadScript(source);
      }
    } catch (error) {
      loadError = error instanceof Error ? error.message : '文档工具加载失败';
    } finally {
      loading = false;
    }
  });

  async function checkWorker() {
    try {
      const response = await fetch('/api/public/tools/health', {
        cache: 'no-store',
        credentials: 'same-origin',
      });
      workerStatus = response.ok ? 'ok' : 'unavailable';
    } catch {
      workerStatus = 'unavailable';
    }
  }

  function loadScript(source: string) {
    return new Promise<void>((resolve, reject) => {
      const script = document.createElement('script');
      script.src = source;
      script.async = false;
      script.onload = () => resolve();
      script.onerror = () => reject(new Error(`脚本资源加载失败：${source}`));
      document.body.appendChild(script);
    });
  }
</script>

<svelte:head>
  <title>文档工具 | 智联 Agent</title>
  <meta name="description" content="智联 Agent 局域网免登录文档处理工具" />
</svelte:head>

<main class="toolbox-shell">
  <header class="toolbox-brandbar">
    <div class="toolbox-brand">
      <span class="toolbox-brand-mark"><BrandMark /></span>
      <span class="toolbox-product">智联 Agent</span>
      <span class="toolbox-divider" aria-hidden="true"></span>
      <strong>文档工具</strong>
    </div>
    <div class="toolbox-meta">
      <span class="toolbox-badge">无需登录</span>
      <span class="toolbox-badge">仅限局域网</span>
      <span class:available={workerStatus === 'ok'} class:unavailable={workerStatus === 'unavailable'} class="toolbox-status">
        {workerStatus === 'checking' ? '转换服务检查中' : workerStatus === 'ok' ? '转换服务可用' : '转换服务未连接'}
      </span>
      <a href="/" target="_blank" rel="noopener noreferrer">打开 Agent</a>
    </div>
  </header>

  <section class="toolbox-notice" aria-label="隐私说明">
    <span aria-hidden="true">✦</span>
    文件仅在当前浏览器和局域网服务器内处理，不发送到互联网；单文件最大 50 MiB。
  </section>

  {#if loading}
    <section class="toolbox-loading" aria-live="polite">
      <span class="loading-orbit" aria-hidden="true"></span>
      <p>正在加载文档工具…</p>
    </section>
  {/if}
  {#if loadError}
    <section class="toolbox-error" role="alert">
      <strong>文档工具暂时无法加载</strong>
      <p>{loadError}</p>
      <button type="button" onclick={() => location.reload()}>重新加载</button>
    </section>
  {/if}
  <div class="toolbox-legacy-host" class:ready={!loading && !loadError} bind:this={legacyHost}></div>
</main>
