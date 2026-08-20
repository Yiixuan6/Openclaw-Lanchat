export type User = {
  id: string;
  username: string;
  nickname: string;
  department: 'technology' | 'business' | 'market';
};

export type AccountMemory = {
  content: string;
  version: number;
  autoEnabled: boolean;
  pendingTurns: number;
  updatedAt?: string;
  generatedAt?: string;
};

export type MemoryRevision = {
  id: string;
  version: number;
  createdAt: string;
};

export type Conversation = {
  id: string;
  title: string;
  archived: boolean;
  createdAt: string;
  updatedAt: string;
};

export type Message = {
  id: string;
  conversationId: string;
  role: 'user' | 'assistant' | 'system';
  content: string;
  status: 'pending' | 'streaming' | 'completed' | 'failed' | 'cancelled';
  createdAt: string;
	attachments?: Attachment[];
};

export type Attachment = {
	id: string;
	conversationId: string;
	messageId?: string;
	name: string;
	extension: string;
	mediaType: string;
	sizeBytes: number;
	sha256: string;
	processingMode: 'direct' | 'extractable' | 'stored_only';
	warning?: string;
	createdAt: string;
	attachedAt?: string;
};

export type Health = {
  status: 'ok' | 'degraded';
  services: {
    database: 'ok' | 'unavailable';
    openclaw: 'ok' | 'unavailable';
  };
};

export type TaskStatus = 'draft' | 'queued' | 'running' | 'completed' | 'failed' | 'cancelled' | 'interrupted';

export type Task = {
  id: string;
  title: string;
  prompt: string;
  status: TaskStatus;
  progress?: string;
  resultText?: string;
  errorCode?: string;
  errorMessage?: string;
  retryOfTaskId?: string;
	attemptCount: number;
  createdAt: string;
  updatedAt: string;
  queuedAt?: string;
  startedAt?: string;
  finishedAt?: string;
};

export type TaskAttempt = {
	id: string;
	taskId: string;
	sequence: number;
	prompt: string;
	status: Exclude<TaskStatus, 'draft' | 'queued' | 'running'>;
	resultText?: string;
	errorCode?: string;
	errorMessage?: string;
	createdAt: string;
	finishedAt: string;
};

export type TaskInput = Omit<Attachment, 'conversationId' | 'messageId' | 'attachedAt'> & { taskId: string };

export type TaskOutput = {
  id: string;
  taskId: string;
  name: string;
  extension: string;
  mediaType: string;
  sizeBytes: number;
  sha256: string;
  createdAt: string;
};

export type TaskDetail = { task: Task; inputs: TaskInput[]; outputs: TaskOutput[]; attempts: TaskAttempt[] };

type APIErrorBody = {
  error?: {
    code?: string;
    message?: string;
  };
};

export class APIError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.code = code;
  }
}

export async function getSession(): Promise<User> {
  const result = await requestJSON<{ user: User }>('/api/auth/session');
  return result.user;
}

export async function login(username: string, password: string): Promise<User> {
  const result = await requestJSON<{ user: User }>('/api/auth/login', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  });
  return result.user;
}

export async function logout(): Promise<void> {
  await requestJSON<void>('/api/auth/logout', { method: 'POST' });
}

export async function getProfile(): Promise<User> {
  return (await requestJSON<{ user: User }>('/api/settings/profile')).user;
}

export async function updateProfile(nickname: string): Promise<User> {
  return (await requestJSON<{ user: User }>('/api/settings/profile', {
    method: 'PATCH', body: JSON.stringify({ nickname }),
  })).user;
}

export async function getAccountMemory(): Promise<AccountMemory> {
  return (await requestJSON<{ memory: AccountMemory }>('/api/settings/memory')).memory;
}

export async function saveAccountMemory(content: string, expectedVersion: number): Promise<AccountMemory> {
  return (await requestJSON<{ memory: AccountMemory }>('/api/settings/memory', {
    method: 'PUT', body: JSON.stringify({ content, expectedVersion }),
  })).memory;
}

export async function clearAccountMemory(expectedVersion: number): Promise<AccountMemory> {
  return (await requestJSON<{ memory: AccountMemory }>('/api/settings/memory', {
    method: 'DELETE', body: JSON.stringify({ expectedVersion }),
  })).memory;
}

export async function setAccountMemoryAuto(enabled: boolean): Promise<AccountMemory> {
  return (await requestJSON<{ memory: AccountMemory }>('/api/settings/memory/auto', {
    method: 'PATCH', body: JSON.stringify({ enabled }),
  })).memory;
}

export async function generateAccountMemory(): Promise<void> {
  await requestJSON<{ status: string }>('/api/settings/memory/generate', { method: 'POST' });
}

export async function listMemoryRevisions(): Promise<MemoryRevision[]> {
  return (await requestJSON<{ revisions: MemoryRevision[] }>('/api/settings/memory/revisions')).revisions;
}

export async function restoreMemoryRevision(revisionID: string, expectedVersion: number): Promise<AccountMemory> {
  return (await requestJSON<{ memory: AccountMemory }>(
    `/api/settings/memory/revisions/${encodeURIComponent(revisionID)}/restore`,
    { method: 'POST', body: JSON.stringify({ expectedVersion }) },
  )).memory;
}

export async function getHealth(): Promise<Health> {
  const response = await fetch('/api/health', {
    credentials: 'same-origin',
    headers: { Accept: 'application/json' },
  });
  const body = (await response.json()) as Health;
  return body;
}

export async function listTasks(): Promise<Task[]> {
  return (await requestJSON<{ tasks: Task[] }>('/api/tasks')).tasks;
}

export async function getTask(id: string): Promise<TaskDetail> {
  return requestJSON<TaskDetail>(`/api/tasks/${encodeURIComponent(id)}`);
}

export async function createTask(title: string, prompt: string): Promise<Task> {
  return (await requestJSON<{ task: Task }>('/api/tasks', { method: 'POST', body: JSON.stringify({ title, prompt }) })).task;
}

export async function startTask(id: string): Promise<Task> {
  return (await requestJSON<{ task: Task }>(`/api/tasks/${encodeURIComponent(id)}/start`, { method: 'POST' })).task;
}

export async function stopTask(id: string): Promise<Task> {
  return (await requestJSON<{ task: Task }>(`/api/tasks/${encodeURIComponent(id)}/stop`, { method: 'POST' })).task;
}

export async function retryTask(id: string): Promise<Task> {
  return (await requestJSON<{ task: Task }>(`/api/tasks/${encodeURIComponent(id)}/retry`, { method: 'POST' })).task;
}

export async function continueTask(id: string, prompt: string): Promise<Task> {
	return (await requestJSON<{ task: Task }>(`/api/tasks/${encodeURIComponent(id)}/continue`, {
		method: 'POST', body: JSON.stringify({ prompt }),
	})).task;
}

export async function deleteTask(id: string): Promise<void> {
  await requestJSON<void>(`/api/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function deleteTaskInput(taskId: string, inputId: string): Promise<void> {
  await requestJSON<void>(`/api/tasks/${encodeURIComponent(taskId)}/inputs/${encodeURIComponent(inputId)}`, { method: 'DELETE' });
}

export async function deleteTaskOutput(taskId: string, outputId: string): Promise<void> {
  await requestJSON<void>(`/api/tasks/${encodeURIComponent(taskId)}/outputs/${encodeURIComponent(outputId)}`, { method: 'DELETE' });
}

export function taskOutputDownloadURL(taskId: string, outputId: string): string {
  return `/api/tasks/${encodeURIComponent(taskId)}/outputs/${encodeURIComponent(outputId)}`;
}

export function taskInputPreviewURL(taskId: string, inputId: string): string {
  return `/api/tasks/${encodeURIComponent(taskId)}/inputs/${encodeURIComponent(inputId)}/preview`;
}

export function taskOutputPreviewURL(taskId: string, outputId: string): string {
  return `${taskOutputDownloadURL(taskId, outputId)}/preview`;
}

export function uploadTaskInput(taskId: string, file: File, onProgress: (loaded: number, total: number) => void, signal?: AbortSignal): Promise<TaskInput> {
  return uploadFile<TaskInput>(`/api/tasks/${encodeURIComponent(taskId)}/inputs`, file, onProgress, 'input', signal);
}

export async function listConversations(): Promise<Conversation[]> {
  const result = await requestJSON<{ conversations: Conversation[] }>('/api/conversations');
  return result.conversations;
}

export async function createConversation(title = ''): Promise<Conversation> {
  const result = await requestJSON<{ conversation: Conversation }>('/api/conversations', {
    method: 'POST',
    body: JSON.stringify({ title }),
  });
  return result.conversation;
}

export async function renameConversation(id: string, title: string): Promise<Conversation> {
  const result = await requestJSON<{ conversation: Conversation }>(
    `/api/conversations/${encodeURIComponent(id)}`,
    { method: 'PATCH', body: JSON.stringify({ title }) },
  );
  return result.conversation;
}

export async function deleteConversation(id: string): Promise<void> {
  await requestJSON<void>(`/api/conversations/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export async function listMessages(conversationId: string): Promise<Message[]> {
  const result = await requestJSON<{ messages: Message[] }>(
    `/api/conversations/${encodeURIComponent(conversationId)}/messages`,
  );
  return result.messages;
}

export async function listAttachments(conversationId: string): Promise<Attachment[]> {
	const result = await requestJSON<{ attachments: Attachment[] }>(
		`/api/conversations/${encodeURIComponent(conversationId)}/attachments`,
	);
	return result.attachments;
}

export async function listConversationOutputs(conversationId: string): Promise<Attachment[]> {
	const result = await requestJSON<{ outputs: Attachment[] }>(
		`/api/conversations/${encodeURIComponent(conversationId)}/outputs`,
	);
	return result.outputs;
}

export async function downloadConversationOutputs(conversationId: string, attachmentIds: string[]): Promise<Blob> {
	const headers = new Headers({ Accept: 'application/zip', 'Content-Type': 'application/json' });
	const csrfToken = readCookie('lan_chat_csrf');
	if (csrfToken) headers.set('X-CSRF-Token', csrfToken);
	const response = await fetch(`/api/conversations/${encodeURIComponent(conversationId)}/outputs/download`, {
		method: 'POST',
		headers,
		credentials: 'same-origin',
		body: JSON.stringify({ attachmentIds }),
	});
	if (!response.ok) throw await errorFromResponse(response);
	return response.blob();
}

export function attachmentDownloadURL(conversationId: string, attachmentId: string): string {
	return `/api/conversations/${encodeURIComponent(conversationId)}/attachments/${encodeURIComponent(attachmentId)}`;
}

export function attachmentPreviewURL(conversationId: string, attachmentId: string): string {
	return `${attachmentDownloadURL(conversationId, attachmentId)}/preview`;
}

export function isPreviewableImage(mediaType: string): boolean {
	return ['image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/heic', 'image/heif']
		.includes(mediaType.toLowerCase().split(';', 1)[0].trim());
}

export async function deleteAttachment(conversationId: string, attachmentId: string): Promise<void> {
	await requestJSON<void>(attachmentDownloadURL(conversationId, attachmentId), { method: 'DELETE' });
}

export function uploadAttachment(
	conversationId: string,
	file: File,
	onProgress: (loaded: number, total: number) => void,
	signal?: AbortSignal,
): Promise<Attachment> {
	return uploadFile<Attachment>(`/api/conversations/${encodeURIComponent(conversationId)}/attachments`, file, onProgress, 'attachment', signal);
}

function uploadFile<T>(
	path: string,
	file: File,
	onProgress: (loaded: number, total: number) => void,
	resultKey: 'attachment' | 'input',
	signal?: AbortSignal,
): Promise<T> {
	return new Promise((resolve, reject) => {
		const request = new XMLHttpRequest();
		request.open('POST', path);
		request.responseType = 'json';
		request.withCredentials = true;
		request.setRequestHeader('Accept', 'application/json');
		const csrfToken = readCookie('lan_chat_csrf');
		if (csrfToken) request.setRequestHeader('X-CSRF-Token', csrfToken);
		request.upload.onprogress = (event) => onProgress(event.loaded, event.lengthComputable ? event.total : file.size);
		request.onerror = () => reject(new APIError(0, 'network_error', '文件上传网络连接失败'));
		request.onabort = () => reject(new DOMException('文件上传已取消', 'AbortError'));
		request.onload = () => {
			const body = (request.response ?? {}) as APIErrorBody & Record<string, unknown>;
			const value = body[resultKey] as T | undefined;
			if (request.status >= 200 && request.status < 300 && value) {
				resolve(value);
				return;
			}
			reject(new APIError(
				request.status,
				body.error?.code ?? 'upload_failed',
				body.error?.message ?? `文件上传失败（HTTP ${request.status}）`,
			));
		};
		if (signal) {
			if (signal.aborted) {
				request.abort();
				return;
			}
			signal.addEventListener('abort', () => request.abort(), { once: true });
		}
		const form = new FormData();
		form.append('file', file, file.name);
		request.send(form);
	});
}


export async function stopGeneration(conversationId: string): Promise<boolean> {
  const result = await requestJSON<{ stopped: boolean }>(
    `/api/conversations/${encodeURIComponent(conversationId)}/stop`,
    { method: 'POST' },
  );
  return result.stopped;
}

export type StreamEvent = {
  event: string;
  data: unknown;
};

export async function streamMessage(
	conversationId: string,
	content: string,
	attachmentIds: string[],
  onEvent: (event: StreamEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const response = await fetch(
    `/api/conversations/${encodeURIComponent(conversationId)}/messages`,
    {
      method: 'POST',
      credentials: 'same-origin',
      headers: mutationHeaders(),
		body: JSON.stringify({ content, attachmentIds }),
      signal,
    },
  );
  if (!response.ok) {
    throw await errorFromResponse(response);
  }
  if (!response.body || !response.headers.get('Content-Type')?.startsWith('text/event-stream')) {
    throw new APIError(502, 'invalid_stream', '服务器未返回有效的流式响应');
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
	let sawDone = false;
	let sawCompleted = false;
	let terminalStatus = '';
	const dispatch = (parsed: StreamEvent) => {
		if (parsed.event === 'response.completed') {
			sawCompleted = true;
		}
		if (parsed.event === 'done') {
			sawDone = true;
			terminalStatus = String((parsed.data as { status?: string })?.status ?? '');
		}
		onEvent(parsed);
	};
  while (true) {
    const { value, done } = await reader.read();
    buffer += decoder.decode(value, { stream: !done });
    buffer = buffer.replaceAll('\r\n', '\n');
    let boundary = buffer.indexOf('\n\n');
    while (boundary >= 0) {
      const frame = buffer.slice(0, boundary);
      buffer = buffer.slice(boundary + 2);
      const parsed = parseSSEFrame(frame);
      if (parsed) {
			dispatch(parsed);
      }
      boundary = buffer.indexOf('\n\n');
    }
    if (done) {
      break;
    }
  }
  if (buffer.trim() !== '') {
    const parsed = parseSSEFrame(buffer);
    if (parsed) {
		dispatch(parsed);
    }
  }
	if (!sawDone) {
		throw new APIError(502, 'incomplete_stream', 'AI 回复连接提前中断，已重新加载服务器保存的内容');
	}
	if (terminalStatus === 'completed' && !sawCompleted) {
		throw new APIError(502, 'incomplete_stream', 'AI 回复缺少最终完成内容，请重试');
	}
}

async function requestJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const method = (init.method ?? 'GET').toUpperCase();
  const headers = new Headers(init.headers);
  headers.set('Accept', 'application/json');
  if (init.body !== undefined) {
    headers.set('Content-Type', 'application/json');
  }
  if (!['GET', 'HEAD', 'OPTIONS'].includes(method)) {
    const csrfToken = readCookie('lan_chat_csrf');
    if (csrfToken) {
      headers.set('X-CSRF-Token', csrfToken);
    }
  }
  const response = await fetch(path, {
    ...init,
    headers,
    credentials: 'same-origin',
  });
  if (!response.ok) {
    throw await errorFromResponse(response);
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

function mutationHeaders(): Headers {
  const headers = new Headers({
    Accept: 'text/event-stream',
    'Content-Type': 'application/json',
  });
  const csrfToken = readCookie('lan_chat_csrf');
  if (csrfToken) {
    headers.set('X-CSRF-Token', csrfToken);
  }
  return headers;
}

function readCookie(name: string): string {
  const prefix = `${encodeURIComponent(name)}=`;
  for (const part of document.cookie.split(';')) {
    const value = part.trim();
    if (value.startsWith(prefix)) {
      return decodeURIComponent(value.slice(prefix.length));
    }
  }
  return '';
}

async function errorFromResponse(response: Response): Promise<APIError> {
  let body: APIErrorBody = {};
  try {
    body = (await response.json()) as APIErrorBody;
  } catch {
    // Keep the stable fallback below; never surface raw proxy or Gateway data.
  }
  return new APIError(
    response.status,
    body.error?.code ?? 'request_failed',
    body.error?.message ?? `请求失败（HTTP ${response.status}）`,
  );
}

function parseSSEFrame(frame: string): StreamEvent | null {
  let event = 'message';
  const dataLines: string[] = [];
  for (const line of frame.split('\n')) {
    if (line.startsWith(':')) continue;
    const separator = line.indexOf(':');
    const field = separator >= 0 ? line.slice(0, separator) : line;
    const value = separator >= 0 ? line.slice(separator + 1).replace(/^ /, '') : '';
    if (field === 'event') event = value;
    if (field === 'data') dataLines.push(value);
  }
  if (dataLines.length === 0) return null;
  try {
    return { event, data: JSON.parse(dataLines.join('\n')) as unknown };
  } catch {
    throw new APIError(502, 'invalid_stream_event', '服务器返回了无效的流式事件');
  }
}
