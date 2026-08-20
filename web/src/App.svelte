<script lang="ts">
  import { onMount, tick } from 'svelte';
  import SettingsPanel from './SettingsPanel.svelte';
  import TaskPanel from './TaskPanel.svelte';
  import OutputPanel from './OutputPanel.svelte';
  import BrandMark from './lib/BrandMark.svelte';
  import ImagePreview from './lib/ImagePreview.svelte';
  import Markdown from './lib/Markdown.svelte';
  import ModeIcon from './lib/ModeIcon.svelte';
  import {
    APIError,
    attachmentDownloadURL,
    attachmentPreviewURL,
    createConversation,
    deleteAttachment,
    deleteConversation,
    getHealth,
    getSession,
    isPreviewableImage,
    listConversations,
    listAttachments,
    listMessages,
    login,
    logout,
    renameConversation,
    stopGeneration,
    streamMessage,
    uploadAttachment,
    type Attachment,
    type Conversation,
    type Health,
    type Message,
    type StreamEvent,
    type Task,
    type User,
  } from './lib/api';

  let booting = true;
  let user: User | null = null;
  let username = '';
  let password = '';
  let loginBusy = false;
  let errorMessage = '';
  let health: Health | null = null;
  let conversations: Conversation[] = [];
  let currentConversationId = '';
  let messages: Message[] = [];
  let historyBusy = false;
  let draft = '';
  let generating = false;
  let streamController: AbortController | null = null;
	let uploadController: AbortController | null = null;
	let uploadBusy = false;
	let uploadProgress = 0;
	let uploadLabel = '';
	let pendingAttachments: Attachment[] = [];
  let imagePreview: { src: string; name: string; downloadURL: string } | null = null;
  let fileInput: HTMLInputElement;
  let messagePanel: HTMLElement;
  let activeMode: 'chat' | 'tasks' = 'chat';
  let createMenuOpen = false;
  let accountMenuOpen = false;
  let settingsOpen = false;
  let outputPanelOpen = false;
  let outputRevision = 0;
  let mobileSidebarOpen = false;
  let sidebarTasks: Task[] = [];
  let selectedTaskId = '';
  let taskCreateMode = false;
  let taskPanel: any;

  const taskStatusText: Record<string, string> = {
    draft: '草稿', queued: '排队中', running: '执行中', completed: '已完成', failed: '失败',
    cancelled: '已停止', interrupted: '已中断',
  };

  const departmentAgents: Record<User['department'], { name: string; english: string }> = {
    technology: { name: '技术Agent', english: 'TECHNOLOGY AGENT' },
    business: { name: '办公Agent', english: 'BUSINESS AGENT' },
    market: { name: '市场Agent', english: 'MARKET AGENT' },
  };
  const loginAgent = { name: '智联 Agent', english: '部门智能 AGENT' };

  $: currentConversation = conversations.find((item) => item.id === currentConversationId) ?? null;
  $: activeAgent = user ? departmentAgents[user.department] : loginAgent;
  $: outputCount = messages
    .filter((message) => message.role === 'assistant')
    .reduce((count, message) => count + (message.attachments?.length ?? 0), 0);

  onMount(async () => {
    await refreshHealth();
    try {
      user = await getSession();
      await refreshConversations();
    } catch (error) {
      if (!(error instanceof APIError) || error.status !== 401) {
        errorMessage = readableError(error);
      }
    } finally {
      booting = false;
    }
  });

  async function submitLogin(event: SubmitEvent) {
    event.preventDefault();
    loginBusy = true;
    errorMessage = '';
		activeMode = 'chat';
    try {
      user = await login(username, password);
      password = '';
      await Promise.all([refreshConversations(), refreshHealth()]);
    } catch (error) {
      errorMessage = readableError(error);
    } finally {
      loginBusy = false;
    }
  }

  async function signOut() {
    streamController?.abort();
		uploadController?.abort();
    try {
      await logout();
    } catch {
      // Local state must still be cleared if the server session already ended.
    }
    user = null;
    conversations = [];
    messages = [];
    currentConversationId = '';
    generating = false;
		uploadBusy = false;
    pendingAttachments = [];
    outputPanelOpen = false;
    sidebarTasks = [];
    selectedTaskId = '';
    taskCreateMode = false;
    createMenuOpen = false;
    accountMenuOpen = false;
    settingsOpen = false;
    mobileSidebarOpen = false;
    errorMessage = '';
  }

  function openSettings() {
    accountMenuOpen = false;
    mobileSidebarOpen = false;
    settingsOpen = true;
  }

  async function refreshHealth() {
    try {
      health = await getHealth();
    } catch {
      health = {
        status: 'degraded',
        services: { database: 'unavailable', openclaw: 'unavailable' },
      };
    }
  }

  async function refreshConversations(selectId?: string) {
    conversations = await listConversations();
    const nextId = selectId ?? currentConversationId;
    if (nextId && conversations.some((item) => item.id === nextId)) {
      await selectConversation(nextId);
    } else if (conversations.length > 0) {
      await selectConversation(conversations[0].id);
    } else {
      currentConversationId = '';
      messages = [];
    }
  }

  async function addConversation() {
    if (generating || uploadBusy) return;
    errorMessage = '';
    try {
      const conversation = await createConversation();
      conversations = [conversation, ...conversations];
      await selectConversation(conversation.id);
    } catch (error) {
      errorMessage = readableError(error);
    }
  }

  function switchMode(mode: 'chat' | 'tasks') {
    if ((generating || uploadBusy) && mode !== activeMode) return;
    createMenuOpen = false;
    activeMode = mode;
    mobileSidebarOpen = false;
  }

  async function createConversationFromMenu() {
    createMenuOpen = false;
    mobileSidebarOpen = false;
    activeMode = 'chat';
    await addConversation();
  }

  async function createTaskFromMenu() {
    createMenuOpen = false;
    mobileSidebarOpen = false;
    taskCreateMode = true;
    selectedTaskId = '';
    activeMode = 'tasks';
    await tick();
    taskPanel?.openCreate();
  }

  async function selectSidebarTask(id: string) {
    mobileSidebarOpen = false;
    taskCreateMode = false;
    selectedTaskId = id;
    await tick();
    await taskPanel?.selectTaskFromSidebar(id);
  }

  async function selectConversation(id: string) {
                if ((generating || uploadBusy) && id !== currentConversationId) return;
    mobileSidebarOpen = false;
    outputPanelOpen = false;
    currentConversationId = id;
    historyBusy = true;
    errorMessage = '';
    try {
			const [nextMessages, attachments] = await Promise.all([listMessages(id), listAttachments(id)]);
			messages = nextMessages;
			pendingAttachments = attachments.filter((item) => !item.messageId);
      await scrollToBottom(false);
    } catch (error) {
      errorMessage = readableError(error);
    } finally {
      historyBusy = false;
    }
  }

  async function editCurrentTitle() {
		if (!currentConversation || generating || uploadBusy) return;
    const title = window.prompt('新的对话标题', currentConversation.title);
    if (title === null || title.trim() === currentConversation.title) return;
    try {
      const updated = await renameConversation(currentConversation.id, title);
      conversations = conversations.map((item) => (item.id === updated.id ? updated : item));
    } catch (error) {
      errorMessage = readableError(error);
    }
  }

  async function removeCurrentConversation() {
		if (!currentConversation || generating || uploadBusy) return;
    if (!window.confirm(`确认删除“${currentConversation.title}”及其历史记录吗？此操作不可撤销。`)) return;
    try {
      await deleteConversation(currentConversation.id);
      conversations = conversations.filter((item) => item.id !== currentConversation.id);
      currentConversationId = '';
      messages = [];
			pendingAttachments = [];
      outputPanelOpen = false;
      if (conversations.length > 0) await selectConversation(conversations[0].id);
    } catch (error) {
      errorMessage = readableError(error);
    }
  }

  async function send(event: SubmitEvent) {
    event.preventDefault();
    const content = draft.trim();
		if ((!content && pendingAttachments.length === 0) || !currentConversationId || generating || uploadBusy) return;
		const attachmentIds = pendingAttachments.map((item) => item.id);
    draft = '';
    errorMessage = '';
    generating = true;
    streamController = new AbortController();
    try {
			await streamMessage(currentConversationId, content, attachmentIds, handleStreamEvent, streamController.signal);
      await Promise.all([refreshConversationListOnly(), refreshHealth()]);
    } catch (error) {
      if (!(error instanceof DOMException && error.name === 'AbortError')) {
        errorMessage = readableError(error);
      }
    } finally {
      generating = false;
      streamController = null;
      try {
        messages = await listMessages(currentConversationId);
				const attachedIDs = new Set(messages.flatMap((message) => message.attachments ?? []).map((item) => item.id));
				pendingAttachments = pendingAttachments.filter((item) => !attachedIDs.has(item.id));
      } catch {
        // Keep the already displayed stream if history refresh is unavailable.
      }
      await scrollToBottom(false);
    }
  }

  function handleStreamEvent(streamEvent: StreamEvent) {
    if (streamEvent.event === 'turn.created') {
      const data = streamEvent.data as { userMessage: Message; assistantMessage: Message };
      messages = [...messages, data.userMessage, data.assistantMessage];
			pendingAttachments = [];
    } else if (streamEvent.event === 'text.delta') {
      const { delta } = streamEvent.data as { delta: string };
      const last = messages.at(-1);
      if (last?.role === 'assistant') {
        messages = [...messages.slice(0, -1), { ...last, content: last.content + delta, status: 'streaming' }];
      }
		} else if (streamEvent.event === 'response.completed') {
			const data = streamEvent.data as { message?: Message };
			if (data.message) {
				const index = messages.findIndex((message) => message.id === data.message?.id);
				if (index >= 0) {
					messages = [...messages.slice(0, index), data.message, ...messages.slice(index + 1)];
					outputRevision += 1;
				}
			}
		} else if (streamEvent.event === 'output.warning') {
			const data = streamEvent.data as { message?: string };
			errorMessage = data.message ?? 'AI 已完成回复，但生成文件未能保存';
    } else if (streamEvent.event === 'stream.error') {
      const data = streamEvent.data as { message?: string };
      errorMessage = data.message ?? '生成回复失败';
    }
    void scrollToBottom(true);
  }

  async function stop() {
    if (!currentConversationId || !generating) return;
    try {
      await stopGeneration(currentConversationId);
    } catch (error) {
      errorMessage = readableError(error);
      streamController?.abort();
    }
  }

  async function refreshConversationListOnly() {
    conversations = await listConversations();
  }

	async function chooseFiles(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const files = Array.from(input.files ?? []);
		input.value = '';
		if (!currentConversationId || files.length === 0 || uploadBusy) return;
		if (pendingAttachments.length + files.length > 3) {
			errorMessage = '每条消息最多选择 3 个文件';
			return;
		}
		const allowed = new Set(['doc', 'docx', 'pdf', 'xls', 'xlsx', 'zip', 'jpg', 'jpeg', 'png', 'gif', 'webp', 'heic', 'heif']);
		for (const file of files) {
			const extension = file.name.split('.').at(-1)?.toLowerCase() ?? '';
			if (!allowed.has(extension)) {
				errorMessage = `不支持文件“${file.name}”的类型`;
				return;
			}
			if (file.size === 0 || file.size > 50 * 1024 * 1024) {
				errorMessage = `文件“${file.name}”必须大于 0 且不超过 50 MiB`;
				return;
			}
		}
		uploadBusy = true;
		uploadController = new AbortController();
		errorMessage = '';
		try {
			for (const file of files) {
				uploadProgress = 0;
				uploadLabel = `正在上传 ${file.name}`;
				const uploaded = await uploadAttachment(
					currentConversationId,
					file,
					(loaded, total) => (uploadProgress = total > 0 ? Math.min(100, Math.round((loaded / total) * 100)) : 0),
					uploadController.signal,
				);
				pendingAttachments = [...pendingAttachments, uploaded];
			}
		} catch (error) {
			if (!(error instanceof DOMException && error.name === 'AbortError')) errorMessage = readableError(error);
		} finally {
			uploadBusy = false;
			uploadController = null;
			uploadProgress = 0;
			uploadLabel = '';
		}
	}

	async function removePendingAttachment(item: Attachment) {
		if (!currentConversationId || uploadBusy || generating) return;
		try {
			await deleteAttachment(currentConversationId, item.id);
			pendingAttachments = pendingAttachments.filter((candidate) => candidate.id !== item.id);
		} catch (error) {
			errorMessage = readableError(error);
		}
	}

  function previewAttachment(item: Attachment) {
    if (!isPreviewableImage(item.mediaType)) return;
    imagePreview = {
      src: attachmentPreviewURL(item.conversationId, item.id),
      name: item.name,
      downloadURL: attachmentDownloadURL(item.conversationId, item.id),
    };
  }

	function formatBytes(value: number): string {
		if (value < 1024) return `${value} B`;
		if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`;
		return `${(value / 1024 / 1024).toFixed(1)} MiB`;
	}

	function attachmentCapability(item: Attachment): string {
		if (item.processingMode === 'direct') return 'AI 可读取';
		if (item.processingMode === 'extractable') return '提取文字后读取';
		return '仅保存';
	}

  async function scrollToBottom(smooth: boolean) {
    await tick();
    if (messagePanel) {
      messagePanel.scrollTo({ top: messagePanel.scrollHeight, behavior: smooth ? 'smooth' : 'auto' });
    }
  }

  function readableError(error: unknown): string {
    if (error instanceof APIError || error instanceof Error) return error.message;
    return '发生未知错误，请重试';
  }

  function formatTime(value: string): string {
    return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit' }).format(new Date(value));
  }

  function handleComposerKeydown(event: KeyboardEvent) {
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      event.currentTarget instanceof HTMLTextAreaElement && event.currentTarget.form?.requestSubmit();
    }
  }

  function openMobileCreateMenu(event: MouseEvent) {
    event.stopPropagation();
    mobileSidebarOpen = true;
    createMenuOpen = true;
  }

  function closeMobileSidebar() {
    mobileSidebarOpen = false;
    createMenuOpen = false;
  }
</script>

<svelte:window
  onclick={() => {
    createMenuOpen = false;
    accountMenuOpen = false;
  }}
  onkeydown={(event) => {
    if (event.key === 'Escape') {
      createMenuOpen = false;
      accountMenuOpen = false;
      settingsOpen = false;
      mobileSidebarOpen = false;
    }
  }}
/>

<svelte:head>
  <title>{user ? `${activeAgent.name} | 智联 Agent` : '智联 Agent'}</title>
  <meta name="description" content={`${activeAgent.name} 局域网部门智能助手`} />
</svelte:head>

{#if booting}
  <main class="boot-screen" aria-live="polite">
    <div class="brand-mark"><BrandMark /></div>
    <p>正在连接智联 Agent…</p>
  </main>
{:else if !user}
  <main class="login-page">
    <section class="login-intro" aria-labelledby="product-title">
      <div class="brand-lockup">
        <span class="brand-mark"><BrandMark /></span>
        <span>{activeAgent.english}</span>
      </div>
      <h1 id="product-title">{activeAgent.name}</h1>
      <p>登录后按账户部门进入对应的专属 Agent。</p>
      <ul>
        <li>独立用户与对话空间</li>
        <li>实时流式回复</li>
        <li>本机 Gateway 隔离</li>
      </ul>
    </section>
    <section class="login-card" aria-labelledby="login-title">
      <div>
        <p class="eyebrow">AUTHORIZED ACCESS</p>
        <h2 id="login-title">账号登录</h2>
        <p class="muted">请使用管理员分配的局域网账号。</p>
      </div>
      <form onsubmit={submitLogin}>
        <label>
          <span>用户名</span>
          <input bind:value={username} autocomplete="username" maxlength="32" required />
        </label>
        <label>
          <span>密码</span>
          <input bind:value={password} type="password" autocomplete="current-password" maxlength="1024" required />
        </label>
        {#if errorMessage}
          <p class="form-error" role="alert">{errorMessage}</p>
        {/if}
        <button class="primary-button" type="submit" disabled={loginBusy}>
          {loginBusy ? '正在验证…' : '登录'}
        </button>
      </form>
      <p class="security-note">仅限受信任的局域网设备使用</p>
      <a class="public-toolbox-entry" href="/tools/pdf/" target="_blank" rel="noopener noreferrer">
        <span aria-hidden="true">↗</span>
        无需登录，打开文档工具
      </a>
    </section>
  </main>
{:else}
  <main class="app-shell" class:sidebar-open={mobileSidebarOpen}>
    <button class="sidebar-backdrop" type="button" aria-label="关闭侧栏" onclick={closeMobileSidebar}></button>
    <aside class="sidebar" id="workspace-sidebar" aria-label="工作区导航">
      <header class="sidebar-header">
        <div class="brand-lockup compact">
          <span class="brand-mark"><BrandMark /></span>
          <span>{activeAgent.name}</span>
        </div>
        <div class="sidebar-header-actions">
        <div class="create-menu-host">
          <button
            class="icon-button"
            title="新建"
            aria-label="新建对话或任务"
            aria-expanded={createMenuOpen}
            aria-haspopup="menu"
            onclick={(event) => {
              event.stopPropagation();
              createMenuOpen = !createMenuOpen;
            }}
            disabled={generating || uploadBusy}
          >＋</button>
          {#if createMenuOpen}
            <div class="create-menu" role="menu" aria-label="新建选项">
              <button role="menuitem" onclick={createConversationFromMenu}>
                <span class="menu-icon" aria-hidden="true"><ModeIcon kind="chat" /></span>
                <span>新建对话</span>
              </button>
              <button role="menuitem" onclick={createTaskFromMenu}>
                <span class="menu-icon" aria-hidden="true"><ModeIcon kind="tasks" /></span>
                <span>新建任务</span>
              </button>
            </div>
          {/if}
        </div>
          <button class="sidebar-close-button" type="button" aria-label="关闭侧栏" onclick={closeMobileSidebar}>
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18" /></svg>
          </button>
        </div>
      </header>
      <div class="sidebar-content">
        <div class="mode-switch" role="tablist" aria-label="工作模式">
          <button class:active={activeMode === 'chat'} onclick={() => switchMode('chat')} role="tab" aria-selected={activeMode === 'chat'}>
            <span class="mode-icon" aria-hidden="true"><ModeIcon kind="chat" /></span><span>对话</span>
          </button>
          <button class:active={activeMode === 'tasks'} onclick={() => switchMode('tasks')} role="tab" aria-selected={activeMode === 'tasks'} disabled={(generating || uploadBusy) && activeMode !== 'tasks'}>
            <span class="mode-icon" aria-hidden="true"><ModeIcon kind="tasks" /></span><span>任务</span>
          </button>
          <a class="toolbox-nav-link" href="/tools/pdf/" target="_blank" rel="noopener noreferrer">
            <span class="mode-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24"><path d="M7 3h7l4 4v14H7zM14 3v5h5M10 12h5M10 16h5" /></svg>
            </span>
            <span>文档工具</span>
            <small>新标签页</small>
          </a>
        </div>
        <section class="record-section" aria-label={activeMode === 'chat' ? '对话记录' : '任务记录'}>
          <header class="record-heading">
            <span>{activeMode === 'chat' ? '对话记录' : '任务记录'}</span>
            <small>{activeMode === 'chat' ? conversations.length : sidebarTasks.length}</small>
          </header>
          {#if activeMode === 'chat'}
            <nav class="record-list conversation-list" aria-label="对话列表">
            {#each conversations as conversation (conversation.id)}
              <button
                class:active={conversation.id === currentConversationId}
                onclick={() => selectConversation(conversation.id)}
				    disabled={(generating || uploadBusy) && conversation.id !== currentConversationId}
              >
                <span class="record-title">{conversation.title}</span>
                <time>{formatTime(conversation.updatedAt)}</time>
              </button>
            {:else}
              <div class="empty-list">
                <p>还没有对话</p>
                <small>使用上方“＋”新建</small>
              </div>
            {/each}
            </nav>
          {:else}
            <nav class="record-list task-record-list" aria-label="任务列表">
            {#each sidebarTasks as task (task.id)}
              <button class:active={selectedTaskId === task.id && !taskCreateMode} onclick={() => selectSidebarTask(task.id)}>
                <span class="record-title">{task.title}</span>
                <span class={`task-status ${task.status}`}>{taskStatusText[task.status]}</span>
                <time>{formatTime(task.updatedAt)}</time>
              </button>
            {:else}
              <div class="empty-list">
                <p>还没有任务</p>
                <small>使用上方“＋”新建</small>
              </div>
            {/each}
            </nav>
          {/if}
        </section>
      </div>
      <footer class="account-panel-host">
        {#if accountMenuOpen}
          <div class="account-menu" role="menu" aria-label="账号选项" tabindex="0">
            <div class="account-menu-profile">
              <div class="avatar small">{(user.nickname || user.username).slice(0, 1).toUpperCase()}</div>
              <span><strong>{user.nickname || user.username}</strong><small>@{user.username}</small></span>
            </div>
            <div class="account-menu-separator"></div>
            <button type="button" role="menuitem" onclick={openSettings}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1-2.8 2.8-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.6v.2h-4V21a1.7 1.7 0 0 0-1-1.6 1.7 1.7 0 0 0-1.9.3l-.1.1L4.2 17l.1-.1a1.7 1.7 0 0 0 .3-1.9A1.7 1.7 0 0 0 3 14H2.8v-4H3a1.7 1.7 0 0 0 1.6-1 1.7 1.7 0 0 0-.3-1.9L4.2 7 7 4.2l.1.1a1.7 1.7 0 0 0 1.9.3A1.7 1.7 0 0 0 10 3v-.2h4V3a1.7 1.7 0 0 0 1 1.6 1.7 1.7 0 0 0 1.9-.3l.1-.1L19.8 7l-.1.1a1.7 1.7 0 0 0-.3 1.9 1.7 1.7 0 0 0 1.6 1h.2v4H21a1.7 1.7 0 0 0-1.6 1Z"/></svg>
              <span>设置</span>
            </button>
            <button type="button" role="menuitem" onclick={signOut}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10 5H5v14h5M14 8l4 4-4 4M18 12H9"/></svg>
              <span>退出</span>
            </button>
          </div>
        {/if}
        <button
          class="account-trigger"
          type="button"
          aria-label="打开账号菜单"
          aria-haspopup="menu"
          aria-expanded={accountMenuOpen}
          onclick={(event) => {
            event.stopPropagation();
            accountMenuOpen = !accountMenuOpen;
            createMenuOpen = false;
          }}
        >
          <div class="avatar">{(user.nickname || user.username).slice(0, 1).toUpperCase()}</div>
          <div class="account-trigger-text"><strong>{user.nickname || user.username}</strong><span>@{user.username}</span></div>
          <svg class="account-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m8 10 4 4 4-4" /></svg>
        </button>
      </footer>
    </aside>

    <header class="mobile-app-bar">
      <button
        class="mobile-nav-button"
        type="button"
        aria-label="打开侧栏"
        aria-controls="workspace-sidebar"
        aria-expanded={mobileSidebarOpen}
        onclick={() => (mobileSidebarOpen = true)}
      >
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M4 12h16M4 17h16" /></svg>
      </button>
      <div class="mobile-current-mode">
        <span><ModeIcon kind={activeMode} /></span>
        <strong>{activeMode === 'chat' ? '对话' : '任务'}</strong>
      </div>
      <button class="mobile-create-button" type="button" aria-label="新建对话或任务" onclick={openMobileCreateMenu} disabled={generating || uploadBusy}>＋</button>
    </header>

    {#if activeMode === 'chat'}
      <section class="chat-panel">
      <header class="chat-header">
        <div>
          <h1>{currentConversation?.title ?? '选择一个对话'}</h1>
          <p class:unavailable={health?.services.openclaw !== 'ok'}>
            <span class="status-dot"></span>
            {health?.services.openclaw === 'ok' ? 'AI 已连接' : 'AI 暂不可用'}
          </p>
        </div>
        {#if currentConversation}
          <div class="header-actions">
					<button class="output-folder-button" onclick={() => (outputPanelOpen = true)} disabled={generating || uploadBusy}>
						<span>输出文件</span>{#if outputCount > 0}<strong>{outputCount}</strong>{/if}
					</button>
					<button onclick={editCurrentTitle} disabled={generating || uploadBusy}>改名</button>
					<button class="danger-text" onclick={removeCurrentConversation} disabled={generating || uploadBusy}>删除</button>
          </div>
        {/if}
      </header>

      <div class="message-panel" bind:this={messagePanel} aria-live="polite">
        {#if historyBusy}
          <div class="center-state">正在读取历史记录…</div>
        {:else if !currentConversation}
          <div class="welcome-state">
            <div class="brand-mark large"><BrandMark /></div>
            <h2>开始一次安全协作</h2>
            <p>新建对话后，可进行普通交流或提交标书相关任务。</p>
            <p class="welcome-hint">使用左侧“＋”新建对话或任务。</p>
          </div>
        {:else if messages.length === 0}
          <div class="welcome-state">
            <h2>有什么可以帮你？</h2>
            <p>每个对话都拥有独立上下文，不会与其他用户混合。</p>
          </div>
        {:else}
          <div class="messages">
            {#each messages as message (message.id)}
              <article class:from-user={message.role === 'user'} class="message">
                <div class="message-meta">
                  <strong>{message.role === 'user' ? (user.nickname || user.username) : activeAgent.name}</strong>
                  {#if message.role === 'user'}
                    <span class="message-username">@{user.username}</span>
                  {/if}
                  <time>{formatTime(message.createdAt)}</time>
                </div>
								<div class="message-content">
									{#if message.role === 'assistant'}
										<Markdown content={message.content || (message.status === 'streaming' ? '正在思考…' : '未生成内容')} />
									{:else}
										{message.content || '未提供内容'}
									{/if}
								</div>
						{#if message.role === 'assistant' && message.attachments?.some((item) => isPreviewableImage(item.mediaType))}
							<div class="generated-images" aria-label="AI 生成图片">
								{#each message.attachments.filter((item) => isPreviewableImage(item.mediaType)) as item (item.id)}
									<button class="generated-image" type="button" onclick={() => previewAttachment(item)} aria-label={`预览 ${item.name}`}>
										<img src={attachmentPreviewURL(message.conversationId, item.id)} alt={item.name} loading="lazy" />
									</button>
								{/each}
							</div>
						{/if}
					{#if message.attachments?.length}
							<div class="message-attachments" aria-label="消息附件">
								{#each message.attachments as item (item.id)}
									<div class="message-attachment">
										<span class="file-icon">{item.extension.slice(1).toUpperCase()}</span>
										<span class="file-details">
											<strong>{item.name}</strong>
											<small>{formatBytes(item.sizeBytes)} · {attachmentCapability(item)}</small>
											{#if item.warning}<small class="file-warning">{item.warning}</small>{/if}
										</span>
										<span class="file-actions">
											{#if isPreviewableImage(item.mediaType)}
												<button class="file-action file-action-preview" type="button" onclick={() => previewAttachment(item)}>
													<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6Z"/><circle cx="12" cy="12" r="2.75"/></svg>
													<span>预览</span>
												</button>
											{/if}
											<a class="file-action file-action-download" href={attachmentDownloadURL(message.conversationId, item.id)} download>
												<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v11m0 0 4-4m-4 4-4-4M5 19h14"/></svg>
												<span>下载</span>
											</a>
										</span>
									</div>
								{/each}
							</div>
						{/if}
                {#if message.status === 'failed' || message.status === 'cancelled'}
                  <span class="message-status">{message.status === 'cancelled' ? '已停止' : '生成失败'}</span>
                {/if}
              </article>
            {/each}
          </div>
        {/if}
      </div>

      {#if errorMessage && user}
        <div class="error-banner" role="alert">
          <span>{errorMessage}</span>
          <button aria-label="关闭错误提示" onclick={() => (errorMessage = '')}>×</button>
        </div>
      {/if}

      <footer class="composer-area">
			{#if pendingAttachments.length > 0 || uploadBusy}
				<div class="pending-files" aria-live="polite">
					{#each pendingAttachments as item (item.id)}
						<div class="pending-file">
							<span class="file-icon">{item.extension.slice(1).toUpperCase()}</span>
							<span class="file-details">
								<strong>{item.name}</strong>
								<small>{formatBytes(item.sizeBytes)} · {attachmentCapability(item)}</small>
								{#if item.warning}<small class="file-warning">{item.warning}</small>{/if}
							</span>
							<span class="pending-file-actions">
								{#if isPreviewableImage(item.mediaType)}<button class="preview-button" type="button" onclick={() => previewAttachment(item)}>预览</button>{/if}
								<button type="button" aria-label={`移除 ${item.name}`} onclick={() => removePendingAttachment(item)} disabled={generating || uploadBusy}>移除</button>
							</span>
						</div>
					{/each}
					{#if uploadBusy}
						<div class="upload-progress">
							<div><span>{uploadLabel}</span><strong>{uploadProgress}%</strong></div>
							<progress max="100" value={uploadProgress}>{uploadProgress}%</progress>
							<button type="button" onclick={() => uploadController?.abort()}>取消</button>
						</div>
					{/if}
				</div>
			{/if}
        <form class="composer" onsubmit={send}>
				<input
					type="file"
					bind:this={fileInput}
					accept=".doc,.docx,.pdf,.xls,.xlsx,.zip,.jpg,.jpeg,.png,.gif,.webp,.heic,.heif"
					multiple
					onchange={chooseFiles}
					hidden
				/>
				<button
					class="attachment-button"
					type="button"
					title="添加文件（最多3个，每个50 MiB）"
					aria-label="添加文件"
					onclick={() => fileInput?.click()}
					disabled={!currentConversation || generating || uploadBusy || pendingAttachments.length >= 3}
				>＋</button>
          <textarea
            bind:value={draft}
            onkeydown={handleComposerKeydown}
            placeholder={currentConversation ? '输入消息，Enter 发送，Shift+Enter 换行' : '请先新建或选择对话'}
            maxlength="65536"
            rows="1"
				disabled={!currentConversation || generating || uploadBusy}
            aria-label="消息内容"
          ></textarea>
          {#if generating}
            <button class="stop-button" type="button" onclick={stop}>停止</button>
          {:else}
					<button class="send-button" type="submit" disabled={!currentConversation || uploadBusy || (!draft.trim() && pendingAttachments.length === 0)} aria-label="发送消息">发送</button>
          {/if}
        </form>
			<p>支持常见文档、ZIP 和图片，单文件最大 50 MiB；图片可在浏览器中受控预览，但可能无法被当前模型读取。</p>
      </footer>
      </section>
    {:else}
      <TaskPanel bind:this={taskPanel} bind:tasks={sidebarTasks} bind:selectedId={selectedTaskId} bind:createMode={taskCreateMode} />
    {/if}
  </main>
	{#if settingsOpen}
		<SettingsPanel {user} onclose={() => (settingsOpen = false)} onuserchange={(updated) => (user = updated)} />
	{/if}
	{#if imagePreview}
		<ImagePreview src={imagePreview.src} name={imagePreview.name} downloadURL={imagePreview.downloadURL} close={() => (imagePreview = null)} />
	{/if}
	{#if outputPanelOpen && currentConversation}
		{#key `${currentConversation.id}:${outputRevision}`}
			<OutputPanel
				conversationId={currentConversation.id}
				conversationTitle={currentConversation.title}
				onclose={() => (outputPanelOpen = false)}
				onpreview={previewAttachment}
			/>
		{/key}
	{/if}
{/if}
