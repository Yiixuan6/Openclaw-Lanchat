<script lang="ts">
  import { onMount } from 'svelte';
  import ImagePreview from './lib/ImagePreview.svelte';
  import Markdown from './lib/Markdown.svelte';
  import {
    APIError, continueTask, createTask, deleteTask, deleteTaskInput, deleteTaskOutput, getTask, listTasks,
    isPreviewableImage, retryTask, startTask, stopTask, taskInputPreviewURL, taskOutputDownloadURL,
    taskOutputPreviewURL, uploadTaskInput,
    type Task, type TaskDetail, type TaskInput, type TaskOutput,
  } from './lib/api';

  export let tasks: Task[] = [];
  export let selectedId = '';
  export let createMode = false;
  let detail: TaskDetail | null = null;
  let title = '';
  let prompt = '';
	let continuationPrompt = '';
  let busy = false;
  let uploadBusy = false;
  let uploadProgress = 0;
  let errorMessage = '';
  let imagePreview: { src: string; name: string; downloadURL?: string } | null = null;
  let fileInput: HTMLInputElement;
  let pollHandle: number | undefined;

  const taskInputExtensions = new Set([
    'txt', 'md', 'csv', 'json', 'html', 'htm', 'xml', 'yaml', 'yml', 'toml', 'ini', 'log', 'sql',
    'py', 'js', 'ts', 'tsx', 'jsx', 'go', 'rs', 'java', 'c', 'h', 'cpp', 'hpp', 'cs', 'php', 'rb', 'sh', 'ps1',
    'doc', 'docx', 'pdf', 'xls', 'xlsx', 'pptx', 'zip',
    'jpg', 'jpeg', 'png', 'gif', 'webp', 'heic', 'heif',
  ]);
  const maxTaskInputBytes = 100 * 1024 * 1024;

  function currentTaskInputBytes() {
    return detail?.inputs.reduce((total, item) => total + item.sizeBytes, 0) ?? 0;
  }

  onMount(() => {
    void refresh();
    pollHandle = window.setInterval(() => {
      if (detail && ['queued', 'running'].includes(detail.task.status)) void refresh(false);
    }, 2000);
    return () => { if (pollHandle) window.clearInterval(pollHandle); };
  });

  async function refresh(selectFirst = true) {
    try {
      tasks = await listTasks();
      if (!selectedId && selectFirst && tasks.length && !createMode) selectedId = tasks[0].id;
      if (selectedId) {
        detail = await getTask(selectedId);
        tasks = tasks.map((item) => item.id === detail?.task.id ? detail.task : item);
      } else detail = null;
    } catch (error) { errorMessage = readableError(error); }
  }

  async function selectTask(id: string) {
    createMode = false;
    selectedId = id;
    errorMessage = '';
    try { detail = await getTask(id); } catch (error) { errorMessage = readableError(error); }
  }

  async function create(event: SubmitEvent) {
    event.preventDefault();
    if (!title.trim() || !prompt.trim() || busy) return;
    busy = true; errorMessage = '';
    try {
      const task = await createTask(title, prompt);
      title = ''; prompt = ''; selectedId = task.id; createMode = false;
      await refresh();
    } catch (error) { errorMessage = readableError(error); }
    finally { busy = false; }
  }

  async function begin() {
    if (!detail || busy) return;
    busy = true; errorMessage = '';
    try { await startTask(detail.task.id); await refresh(false); }
    catch (error) { errorMessage = readableError(error); }
    finally { busy = false; }
  }

  async function cancel() {
    if (!detail || busy) return;
    busy = true;
    try { await stopTask(detail.task.id); await refresh(false); }
    catch (error) { errorMessage = readableError(error); }
    finally { busy = false; }
  }

  async function retry() {
    if (!detail || busy) return;
    busy = true;
    try {
      const next = await retryTask(detail.task.id);
      selectedId = next.id;
      await refresh(false);
    } catch (error) { errorMessage = readableError(error); }
    finally { busy = false; }
  }

	async function continueCurrent(event: SubmitEvent) {
		event.preventDefault();
		if (!detail || busy || !continuationPrompt.trim()) return;
		busy = true; errorMessage = '';
		try {
			await continueTask(detail.task.id, continuationPrompt);
			continuationPrompt = '';
			await refresh(false);
		} catch (error) { errorMessage = readableError(error); }
		finally { busy = false; }
	}

  async function remove() {
    if (!detail || busy || !window.confirm(`确认删除任务“${detail.task.title}”及其全部输入和输出文件吗？`)) return;
    busy = true;
    try {
      await deleteTask(detail.task.id);
      selectedId = ''; detail = null; createMode = false;
      await refresh();
    } catch (error) { errorMessage = readableError(error); }
    finally { busy = false; }
  }

  async function chooseFiles(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    const files = Array.from(input.files ?? []); input.value = '';
    if (!detail || detail.task.status !== 'draft' || !files.length || uploadBusy) return;
    const selectedBytes = files.reduce((total, file) => total + file.size, 0);
    if (currentTaskInputBytes() + selectedBytes > maxTaskInputBytes) {
      errorMessage = '每个任务的全部输入文件合计不能超过 100 MiB'; return;
    }
    for (const file of files) {
      const extension = file.name.split('.').at(-1)?.toLowerCase() ?? '';
      if (!taskInputExtensions.has(extension) || file.size <= 0 || file.size > 50 * 1024 * 1024) {
        errorMessage = `文件“${file.name}”类型不受支持，或大小不在 1 B 至 50 MiB 范围内`; return;
      }
    }
    uploadBusy = true; errorMessage = '';
    try {
      for (const file of files) {
        uploadProgress = 0;
        await uploadTaskInput(detail.task.id, file, (loaded, total) => uploadProgress = total ? Math.round(loaded / total * 100) : 0);
      }
      detail = await getTask(detail.task.id);
    } catch (error) { errorMessage = readableError(error); }
    finally { uploadBusy = false; uploadProgress = 0; }
  }

  async function removeInput(item: TaskInput) {
    if (!detail || busy) return;
    try { await deleteTaskInput(detail.task.id, item.id); detail = await getTask(detail.task.id); }
    catch (error) { errorMessage = readableError(error); }
  }

  async function removeOutput(id: string) {
    if (!detail || busy || !window.confirm('确认删除这个生成文件吗？')) return;
    try { await deleteTaskOutput(detail.task.id, id); detail = await getTask(detail.task.id); }
    catch (error) { errorMessage = readableError(error); }
  }

  function previewInput(item: TaskInput) {
    if (!detail || !isPreviewableImage(item.mediaType)) return;
    imagePreview = { src: taskInputPreviewURL(detail.task.id, item.id), name: item.name };
  }

  function previewOutput(item: TaskOutput) {
    if (!detail || !isPreviewableImage(item.mediaType)) return;
    imagePreview = {
      src: taskOutputPreviewURL(detail.task.id, item.id),
      name: item.name,
      downloadURL: taskOutputDownloadURL(detail.task.id, item.id),
    };
  }

  const statusText: Record<string, string> = {
    draft: '草稿', queued: '排队中', running: '执行中', completed: '已完成', failed: '失败',
    cancelled: '已停止', interrupted: '服务重启时中断',
  };

  function readableError(error: unknown) { return error instanceof APIError || error instanceof Error ? error.message : '操作失败，请重试'; }
  function formatBytes(value: number) {
    if (value < 1024) return `${value} B`;
    if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`;
    if (value < 1024 ** 3) return `${(value / 1024 ** 2).toFixed(1)} MiB`;
    return `${(value / 1024 ** 3).toFixed(2)} GiB`;
  }

  export function openCreate() {
    createMode = true;
    selectedId = '';
    detail = null;
    errorMessage = '';
  }

  export async function selectTaskFromSidebar(id: string) {
    await selectTask(id);
  }
</script>

<section class="task-panel">
  <header class="task-header">
    <div><h1>后台任务</h1><p>关闭浏览器后任务仍会继续，当前全局一次执行 1 个任务。</p></div>
  </header>
  {#if errorMessage}<div class="error-banner"><span>{errorMessage}</span><button onclick={() => errorMessage = ''}>×</button></div>{/if}
  <div class="task-detail">
      {#if !detail}
        <form class="task-create" onsubmit={create}>
          <h2>新建后台任务</h2>
          <label><span>任务标题</span><input bind:value={title} maxlength="160" required placeholder="例如：整理招标文件并生成检查清单" /></label>
          <label><span>任务要求</span><textarea bind:value={prompt} maxlength="65536" required rows="10" placeholder="写清楚目标、格式和期望输出文件。"></textarea></label>
          <button class="primary-button" disabled={busy}>创建草稿</button>
        </form>
      {:else}
        <article class="task-card">
          <div class="task-title-row"><div><h2>{detail.task.title}</h2><span class={`task-status ${detail.task.status}`}>{statusText[detail.task.status]}</span></div>
            <button class="danger-text" onclick={remove} disabled={busy || detail.task.status === 'running'}>删除任务</button></div>
          <section><h3>任务要求</h3><div class="task-prompt">{detail.task.prompt}</div></section>
          <section><h3>输入文件 <small>{formatBytes(currentTaskInputBytes())} / 100 MiB</small></h3>
            {#if detail.inputs.length}<div class="task-files">{#each detail.inputs as item (item.id)}<div><span><strong>{item.name}</strong><small>{formatBytes(item.sizeBytes)} · {item.sha256.slice(0, 12)}…</small>{#if item.warning}<small class="task-file-warning">{item.warning}</small>{/if}</span><span class="file-actions">{#if isPreviewableImage(item.mediaType)}<button class="file-action file-action-preview" onclick={() => previewInput(item)}><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6Z"/><circle cx="12" cy="12" r="2.75"/></svg><span>预览</span></button>{/if}{#if detail.task.status === 'draft'}<button onclick={() => removeInput(item)}>移除</button>{/if}</span></div>{/each}</div>{:else}<p class="muted">没有输入文件；纯文本任务可直接开始。</p>{/if}
            {#if detail.task.status === 'draft'}
              <input bind:this={fileInput} type="file" accept=".txt,.md,.csv,.json,.html,.htm,.xml,.yaml,.yml,.toml,.ini,.log,.sql,.py,.js,.ts,.tsx,.jsx,.go,.rs,.java,.c,.h,.cpp,.hpp,.cs,.php,.rb,.sh,.ps1,.doc,.docx,.pdf,.xls,.xlsx,.pptx,.zip,.jpg,.jpeg,.png,.gif,.webp,.heic,.heif" multiple onchange={chooseFiles} hidden />
              <button class="secondary-button" onclick={() => fileInput?.click()} disabled={uploadBusy || currentTaskInputBytes() >= maxTaskInputBytes}>{uploadBusy ? `上传中 ${uploadProgress}%` : '添加输入文件'}</button>
            {/if}
            <p class="muted task-input-types">可添加多份常见文档、UTF-8 文本/代码、ZIP 和图片；单文件最大 50 MiB，全部输入合计最大 100 MiB。</p>
            <p class="task-image-warning">图片可能无法被当前模型读取或处理。</p>
          </section>
          {#if detail.task.progress}<div class="task-progress"><span class="spinner"></span>{detail.task.progress}</div>{/if}
          {#if detail.task.resultText}<section><h3>执行结果</h3><div class="task-result"><Markdown content={detail.task.resultText} /></div></section>{/if}
          {#if detail.task.errorMessage}<div class="task-error"><strong>{detail.task.errorCode}</strong><span>{detail.task.errorMessage}</span></div>{/if}
		  {#if detail.attempts.length}<section><h3>执行记录 <small>共 {detail.attempts.length} 轮</small></h3><div class="task-attempts">{#each detail.attempts as attempt (attempt.id)}<details open={attempt.sequence === detail.task.attemptCount}><summary><span>第 {attempt.sequence} 轮</span><span class={`task-status ${attempt.status}`}>{statusText[attempt.status]}</span></summary><div class="task-attempt-body"><strong>本轮要求</strong><p>{attempt.prompt}</p>{#if attempt.resultText}<strong>本轮结果</strong><div class="attempt-result"><Markdown content={attempt.resultText} /></div>{/if}{#if attempt.errorMessage}<p class="task-attempt-error"><b>{attempt.errorCode}</b> {attempt.errorMessage}</p>{/if}</div></details>{/each}</div></section>{/if}
          {#if detail.outputs.length}<section><h3>生成文件</h3><div class="task-files outputs">{#each detail.outputs as item (item.id)}<div><span><strong>{item.name}</strong><small>{formatBytes(item.sizeBytes)} · SHA256 {item.sha256.slice(0, 16)}…</small></span><span class="file-actions">{#if isPreviewableImage(item.mediaType)}<button class="file-action file-action-preview" onclick={() => previewOutput(item)}><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6Z"/><circle cx="12" cy="12" r="2.75"/></svg><span>预览</span></button>{/if}<a class="file-action file-action-download" href={taskOutputDownloadURL(detail.task.id, item.id)} download><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v11m0 0 4-4m-4 4-4-4M5 19h14"/></svg><span>下载</span></a><button onclick={() => removeOutput(item.id)}>删除</button></span></div>{/each}</div><p class="muted">输出不设单文件、文件数量或每任务总量上限，但仍受账号存储配额和服务器剩余空间约束。浏览器可按自身设置选择保存位置。</p></section>{/if}
		  {#if ['completed','failed','cancelled','interrupted'].includes(detail.task.status)}<section><h3>继续当前任务</h3><form class="task-continuation" onsubmit={continueCurrent}><textarea bind:value={continuationPrompt} maxlength="65536" rows="4" required placeholder="输入补充要求或纠正意见。系统会保留原任务文件和同一 AI 会话上下文。"></textarea><button class="primary-button" disabled={busy || !continuationPrompt.trim()}>继续任务</button></form><p class="muted">继续任务会复用当前任务上下文；“建立重试副本”用于完全重新开始。</p></section>{/if}
          <footer class="task-actions">
            {#if detail.task.status === 'draft'}<button class="primary-button" onclick={begin} disabled={busy || uploadBusy}>开始任务</button>{/if}
            {#if detail.task.status === 'queued' || detail.task.status === 'running'}<button class="stop-button" onclick={cancel} disabled={busy}>停止任务</button>{/if}
			{#if ['completed','failed','cancelled','interrupted'].includes(detail.task.status)}<button class="secondary-button" onclick={retry} disabled={busy}>建立重试副本</button>{/if}
          </footer>
        </article>
      {/if}
  </div>
</section>

{#if imagePreview}
  <ImagePreview src={imagePreview.src} name={imagePreview.name} downloadURL={imagePreview.downloadURL ?? ''} close={() => (imagePreview = null)} />
{/if}
