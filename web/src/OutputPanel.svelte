<script lang="ts">
  import { onMount } from 'svelte';
  import {
    attachmentDownloadURL,
    attachmentPreviewURL,
    downloadConversationOutputs,
    isPreviewableImage,
    listConversationOutputs,
    type Attachment,
  } from './lib/api';

  export let conversationId: string;
  export let conversationTitle: string;
  export let onclose: () => void;
  export let onpreview: (item: Attachment) => void;

  let outputs: Attachment[] = [];
  let selected = new Set<string>();
  let loading = true;
  let downloading = false;
  let errorMessage = '';

  onMount(load);

  async function load() {
    loading = true;
    errorMessage = '';
    try {
      outputs = await listConversationOutputs(conversationId);
      selected = new Set([...selected].filter((id) => outputs.some((item) => item.id === id)));
    } catch (error) {
      errorMessage = readableError(error);
    } finally {
      loading = false;
    }
  }

  function toggle(outputId: string) {
    const next = new Set(selected);
    if (next.has(outputId)) next.delete(outputId);
    else next.add(outputId);
    selected = next;
  }

  function toggleAll() {
    selected = selected.size === outputs.length ? new Set() : new Set(outputs.map((item) => item.id));
  }

  async function downloadSelected() {
    if (selected.size === 0 || downloading) return;
    downloading = true;
    errorMessage = '';
    try {
      const ordered = outputs.filter((item) => selected.has(item.id)).map((item) => item.id);
      const blob = await downloadConversationOutputs(conversationId, ordered);
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = `${safeFilename(conversationTitle || '对话')}-输出文件.zip`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
    } catch (error) {
      errorMessage = readableError(error);
    } finally {
      downloading = false;
    }
  }

  function safeFilename(value: string): string {
    return value.replace(/[\\/:*?"<>|]+/g, '-').trim().slice(0, 80) || '对话';
  }

  function readableError(error: unknown): string {
    return error instanceof Error ? error.message : '读取输出文件失败';
  }

  function formatBytes(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  }

  function formatDate(value: string): string {
    return new Intl.DateTimeFormat('zh-CN', {
      month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
    }).format(new Date(value));
  }
</script>

<button class="output-backdrop" type="button" aria-label="关闭输出文件" onclick={onclose}></button>
<div class="output-panel" role="dialog" aria-modal="true" aria-labelledby="output-panel-title">
  <header>
    <div>
      <span>当前对话</span>
      <h2 id="output-panel-title">输出文件</h2>
      <p>{conversationTitle}</p>
    </div>
    <button class="close-button" type="button" aria-label="关闭" onclick={onclose}>×</button>
  </header>

  <div class="output-toolbar">
    <button type="button" onclick={toggleAll} disabled={loading || outputs.length === 0}>
      {selected.size === outputs.length && outputs.length > 0 ? '取消全选' : '全选'}
    </button>
    <span>{outputs.length} 个文件 · 已选 {selected.size} 个</span>
    <button class="download-selected" type="button" onclick={downloadSelected} disabled={selected.size === 0 || downloading}>
      {downloading ? '正在打包…' : '下载已选'}
    </button>
  </div>

  {#if errorMessage}
    <div class="output-error" role="alert">{errorMessage}</div>
  {/if}

  <div class="output-list">
    {#if loading}
      <div class="output-empty">正在读取输出文件…</div>
    {:else}
      {#each outputs as item (item.id)}
        <article class:selected={selected.has(item.id)}>
          <label class="output-selector" aria-label={`选择 ${item.name}`}>
            <input type="checkbox" checked={selected.has(item.id)} onchange={() => toggle(item.id)} />
          </label>
          {#if isPreviewableImage(item.mediaType)}
            <button class="output-thumbnail" type="button" onclick={() => onpreview(item)} aria-label={`预览 ${item.name}`}>
              <img src={attachmentPreviewURL(conversationId, item.id)} alt="" loading="lazy" />
            </button>
          {:else}
            <span class="output-icon">{item.extension.replace('.', '').slice(0, 4).toUpperCase()}</span>
          {/if}
          <div class="output-details">
            <strong title={item.name}>{item.name}</strong>
            <small>{formatBytes(item.sizeBytes)} · {formatDate(item.createdAt)}</small>
          </div>
          <div class="output-actions">
            {#if isPreviewableImage(item.mediaType)}
              <button type="button" onclick={() => onpreview(item)}>预览</button>
            {/if}
            <a href={attachmentDownloadURL(conversationId, item.id)} download>下载</a>
          </div>
        </article>
      {:else}
        <div class="output-empty">
          <strong>暂无输出文件</strong>
          <span>让 Agent 生成图片、文档或表格后，文件会出现在这里。</span>
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .output-backdrop { position: fixed; z-index: 80; inset: 0; border: 0; background: rgb(15 29 50 / 34%); backdrop-filter: blur(2px); }
  .output-panel { position: fixed; z-index: 81; inset: 0 0 0 auto; display: grid; width: min(92vw, 520px); min-height: 0; grid-template-rows: auto auto auto 1fr; background: #f8fafc; box-shadow: -18px 0 46px rgb(23 41 66 / 22%); }
  header { display: flex; align-items: flex-start; justify-content: space-between; padding: 22px 22px 18px; border-bottom: 1px solid #e1e8f0; background: #fff; }
  header span { color: #73839a; font-size: 11px; }
  header h2 { margin: 3px 0 4px; color: #172b46; font-size: 21px; }
  header p { max-width: 390px; margin: 0; overflow: hidden; color: #718096; font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
  .close-button { width: 36px; height: 36px; border: 1px solid #d8e1ec; border-radius: 10px; color: #65758a; background: #fff; font-size: 24px; line-height: 1; }
  .output-toolbar { display: grid; grid-template-columns: auto 1fr auto; gap: 10px; align-items: center; padding: 12px 18px; border-bottom: 1px solid #e3eaf2; background: #fff; }
  .output-toolbar button, .output-actions button, .output-actions a { min-height: 34px; padding: 7px 11px; border: 1px solid #d4dfec; border-radius: 9px; color: #31516f; background: #fff; font: inherit; font-size: 12px; text-decoration: none; }
  .output-toolbar span { color: #77869a; font-size: 11px; }
  .output-toolbar .download-selected { border-color: #236dcc; color: #fff; background: #2874d5; }
  button:disabled { cursor: not-allowed; opacity: .48; }
  .output-error { margin: 12px 18px 0; padding: 10px 12px; border: 1px solid #f1c7c7; border-radius: 9px; color: #9f3030; background: #fff4f4; font-size: 12px; }
  .output-list { min-height: 0; overflow-y: auto; padding: 14px 18px 24px; }
  article { display: grid; grid-template-columns: auto 48px minmax(0, 1fr) auto; gap: 11px; align-items: center; margin-bottom: 9px; padding: 11px; border: 1px solid #dde5ef; border-radius: 12px; background: #fff; }
  article.selected { border-color: #76a6e5; box-shadow: 0 0 0 2px rgb(39 116 213 / 9%); }
  .output-selector { display: grid; place-items: center; }
  .output-selector input { width: 17px; height: 17px; accent-color: #2874d5; }
  .output-thumbnail { width: 48px; height: 48px; padding: 0; overflow: hidden; border: 1px solid #d9e2ed; border-radius: 9px; background: #eef3f8; }
  .output-thumbnail img { width: 100%; height: 100%; object-fit: cover; }
  .output-icon { display: grid; width: 48px; height: 48px; place-items: center; border-radius: 9px; color: #2866b5; background: #eaf2fd; font-size: 10px; font-weight: 700; }
  .output-details { min-width: 0; }
  .output-details strong, .output-details small { display: block; }
  .output-details strong { overflow: hidden; color: #243a54; font-size: 13px; text-overflow: ellipsis; white-space: nowrap; }
  .output-details small { margin-top: 5px; color: #8491a3; font-size: 10px; }
  .output-actions { display: flex; gap: 6px; }
  .output-actions a { border-color: #bdd3ef; color: #1e64bc; background: #edf5ff; }
  .output-empty { display: grid; min-height: 190px; place-content: center; gap: 7px; color: #8a97a8; text-align: center; font-size: 12px; }
  .output-empty strong { color: #54667d; font-size: 14px; }
  @media (max-width: 600px) {
    .output-panel { inset: 54px 0 0; width: 100%; border-radius: 16px 16px 0 0; }
    header { padding: 17px 16px 14px; }
    .output-toolbar { grid-template-columns: auto 1fr; padding: 10px 13px; }
    .output-toolbar .download-selected { grid-column: 1 / -1; }
    .output-list { padding: 12px 12px 22px; }
    article { grid-template-columns: auto 42px minmax(0, 1fr); }
    .output-thumbnail, .output-icon { width: 42px; height: 42px; }
    .output-actions { grid-column: 2 / -1; justify-content: flex-end; }
  }
</style>
