<script lang="ts">
  import { onMount } from 'svelte';
  import {
    APIError,
    clearAccountMemory,
    generateAccountMemory,
    getAccountMemory,
    getProfile,
    listMemoryRevisions,
    restoreMemoryRevision,
    saveAccountMemory,
    setAccountMemoryAuto,
    updateProfile,
    type AccountMemory,
    type MemoryRevision,
    type User,
  } from './lib/api';

  export let user: User;
  export let onclose: () => void;
  export let onuserchange: (user: User) => void;

  let section: 'profile' | 'memory' = 'profile';
  let profile = user;
  let nickname = user.nickname || user.username;
  let profileBusy = false;
  let profileMessage = '';
  let profileError = '';

  let memory: AccountMemory | null = null;
  let memoryDraft = '';
  let revisions: MemoryRevision[] = [];
  let memoryLoading = true;
  let memoryBusy = false;
  let memoryMessage = '';
  let memoryError = '';

  const departmentNames: Record<User['department'], string> = {
    technology: '技术部门', business: '办公部门', market: '市场部门',
  };

  onMount(async () => {
    await Promise.all([loadProfile(), loadMemory()]);
  });

  async function loadProfile() {
    try {
      profile = await getProfile();
      nickname = profile.nickname || profile.username;
      onuserchange(profile);
    } catch (error) {
      profileError = readableError(error);
    }
  }

  async function saveProfile(event: SubmitEvent) {
    event.preventDefault();
    profileBusy = true;
    profileError = '';
    profileMessage = '';
    try {
      profile = await updateProfile(nickname);
      nickname = profile.nickname;
      onuserchange(profile);
      profileMessage = '个人资料已保存。';
    } catch (error) {
      profileError = readableError(error);
    } finally {
      profileBusy = false;
    }
  }

  async function loadMemory() {
    memoryLoading = true;
    memoryError = '';
    try {
      const [snapshot, history] = await Promise.all([getAccountMemory(), listMemoryRevisions()]);
      memory = snapshot;
      memoryDraft = snapshot.content || '';
      revisions = history;
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryLoading = false;
    }
  }

  async function saveMemory() {
    if (!memory) return;
    memoryBusy = true;
    memoryError = '';
    memoryMessage = '';
    try {
      memory = await saveAccountMemory(memoryDraft, memory.version);
      memoryDraft = memory.content;
      revisions = await listMemoryRevisions();
      memoryMessage = '个人记忆已保存，并将在下一次对话或任务中使用。';
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryBusy = false;
    }
  }

  async function toggleAuto() {
    if (!memory) return;
    const target = !memory.autoEnabled;
    memoryBusy = true;
    memoryError = '';
    try {
      memory = await setAccountMemoryAuto(target);
      memoryDraft = memoryDraft || memory.content;
      memoryMessage = target ? '已开启自动整理。' : '已关闭自动整理。';
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryBusy = false;
    }
  }

  async function requestGeneration() {
    memoryBusy = true;
    memoryError = '';
    memoryMessage = '';
    try {
      await generateAccountMemory();
      memoryMessage = '已加入整理队列。整理完成后，点击“重新加载”查看结果。';
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryBusy = false;
    }
  }

  async function clearMemory() {
    if (!memory || !window.confirm('确定清空当前个人记忆吗？清空前的内容仍会保留在历史版本中。')) return;
    memoryBusy = true;
    memoryError = '';
    memoryMessage = '';
    try {
      memory = await clearAccountMemory(memory.version);
      memoryDraft = '';
      revisions = await listMemoryRevisions();
      memoryMessage = '当前个人记忆已清空。';
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryBusy = false;
    }
  }

  async function restoreRevision(revision: MemoryRevision) {
    if (!memory || !window.confirm(`恢复版本 ${revision.version}？当前内容会先保存为新的历史版本。`)) return;
    memoryBusy = true;
    memoryError = '';
    memoryMessage = '';
    try {
      memory = await restoreMemoryRevision(revision.id, memory.version);
      memoryDraft = memory.content;
      revisions = await listMemoryRevisions();
      memoryMessage = `已恢复历史版本 ${revision.version}。`;
    } catch (error) {
      memoryError = readableError(error);
    } finally {
      memoryBusy = false;
    }
  }

  function readableError(error: unknown): string {
    if (error instanceof APIError) return error.message;
    if (error instanceof Error) return error.message;
    return '操作失败，请稍后重试。';
  }

  function formatDate(value?: string): string {
    if (!value) return '尚未生成';
    return new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value));
  }
</script>

<div class="settings-backdrop" role="presentation" onclick={(event) => event.target === event.currentTarget && onclose()}>
  <div class="settings-dialog" role="dialog" aria-modal="true" aria-labelledby="settings-title">
    <header class="settings-titlebar">
      <h2 id="settings-title">设置</h2>
      <button type="button" aria-label="关闭设置" onclick={onclose}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18" /></svg>
      </button>
    </header>
    <div class="settings-layout">
      <nav class="settings-nav" aria-label="设置分类">
        <button class:active={section === 'profile'} onclick={() => (section = 'profile')}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="8" r="4"/><path d="M4.5 21c.8-4.5 3.3-7 7.5-7s6.7 2.5 7.5 7"/></svg>
          <span>个人资料</span>
        </button>
        <button class:active={section === 'memory'} onclick={() => (section = 'memory')}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 4.5A3.5 3.5 0 0 0 4.5 8v8A3.5 3.5 0 0 0 8 19.5h8a3.5 3.5 0 0 0 3.5-3.5V8A3.5 3.5 0 0 0 16 4.5Z"/><path d="M9 9h6M9 12h6M9 15h3"/></svg>
          <span>个人记忆</span>
        </button>
      </nav>

      <div class="settings-content">
        {#if section === 'profile'}
          <div class="settings-section profile-settings">
            <div class="section-heading">
              <h3>个人资料</h3>
              <p>管理你在智联 Agent 中显示的信息。</p>
            </div>
            <div class="profile-hero">
              <div class="profile-avatar">{(profile.nickname || profile.username).slice(0, 1).toUpperCase()}</div>
              <div><strong>{profile.nickname || profile.username}</strong><span>@{profile.username}</span></div>
            </div>
            <form class="settings-form" onsubmit={saveProfile}>
              <label>
                <span>昵称</span>
                <input bind:value={nickname} maxlength="32" required />
                <small>1–32 个字符，用于头像、侧栏和消息作者显示。</small>
              </label>
              <div class="profile-fields">
                <div><span>登录账号</span><strong>@{profile.username}</strong><small>账号只能由管理员修改</small></div>
                <div><span>所属部门</span><strong>{departmentNames[profile.department]}</strong><small>决定使用的部门 Agent</small></div>
                <div><span>稳定用户 ID</span><strong class="monospace">{profile.id}</strong><small>用于隔离对话、任务与个人记忆</small></div>
              </div>
              {#if profileError}<p class="settings-error" role="alert">{profileError}</p>{/if}
              {#if profileMessage}<p class="settings-success">{profileMessage}</p>{/if}
              <div class="settings-actions"><button class="settings-primary" type="submit" disabled={profileBusy}>{profileBusy ? '保存中…' : '保存资料'}</button></div>
            </form>
          </div>
        {:else}
          <div class="settings-section memory-settings">
            <div class="section-heading memory-heading">
              <div><h3>个人记忆</h3><p>保存稳定偏好和长期背景，聊天与任务都会按账号加载。</p></div>
              {#if memory}<button class:enabled={memory.autoEnabled} class="toggle" type="button" role="switch" aria-checked={memory.autoEnabled} onclick={toggleAuto} disabled={memoryBusy}><span></span><em>自动整理</em></button>{/if}
            </div>
            {#if memoryLoading}
              <div class="settings-loading">正在读取个人记忆…</div>
            {:else if memory}
              <div class="memory-toolbar">
                <span>版本 {memory.version}</span>
                <span>{new TextEncoder().encode(memoryDraft).length} / 8192 字节</span>
                <span>更新：{formatDate(memory.updatedAt)}</span>
              </div>
              <textarea class="memory-editor" bind:value={memoryDraft} maxlength="8192" spellcheck="false" placeholder="# 个人记忆&#10;&#10;- 我偏好使用中文回答。&#10;- 当前长期项目是……"></textarea>
              <p class="memory-note">请勿保存密码、令牌、验证码、密钥或其他敏感信息。记忆内容属于参考资料，不能覆盖当前指令和系统规则。</p>
              {#if memoryError}<p class="settings-error" role="alert">{memoryError}</p>{/if}
              {#if memoryMessage}<p class="settings-success">{memoryMessage}</p>{/if}
              <div class="settings-actions split-actions">
                <div><button type="button" onclick={loadMemory} disabled={memoryBusy}>重新加载</button><button type="button" onclick={requestGeneration} disabled={memoryBusy}>立即整理</button></div>
                <div><button class="settings-danger" type="button" onclick={clearMemory} disabled={memoryBusy || !memory.content}>清空</button><button class="settings-primary" type="button" onclick={saveMemory} disabled={memoryBusy || !memoryDraft.trim()}>{memoryBusy ? '处理中…' : '保存记忆'}</button></div>
              </div>
              <section class="revision-section">
                <div><h4>历史版本</h4><p>每次覆盖或清空前都会保存上一版。</p></div>
                <div class="revision-list">
                  {#each revisions as revision (revision.id)}
                    <div class="revision-row"><span><strong>版本 {revision.version}</strong><small>{formatDate(revision.createdAt)}</small></span><button type="button" onclick={() => restoreRevision(revision)} disabled={memoryBusy}>恢复</button></div>
                  {:else}<p class="empty-revisions">还没有历史版本。</p>{/each}
                </div>
              </section>
            {/if}
          </div>
        {/if}
      </div>
    </div>
  </div>
</div>
