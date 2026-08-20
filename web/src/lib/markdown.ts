import DOMPurify from 'dompurify';
import { marked } from 'marked';

const allowedTags = [
  'p', 'br', 'hr',
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
  'strong', 'em', 'del',
  'ul', 'ol', 'li',
  'blockquote', 'pre', 'code',
  'table', 'thead', 'tbody', 'tr', 'th', 'td',
  'span',
];

function plainAddress(label: string, address: string, kind = ''): HTMLSpanElement {
  const element = document.createElement('span');
  element.className = kind ? `markdown-address ${kind}` : 'markdown-address';
  const normalizedLabel = label.trim();
  const normalizedAddress = address.trim();
  if (!normalizedAddress) {
    element.textContent = normalizedLabel;
  } else if (!normalizedLabel || normalizedLabel === normalizedAddress) {
    element.textContent = normalizedAddress;
  } else {
    element.textContent = `${normalizedLabel}（${normalizedAddress}）`;
  }
  return element;
}

function replaceExternalResources(fragment: DocumentFragment): void {
  for (const link of Array.from(fragment.querySelectorAll('a'))) {
    link.replaceWith(plainAddress(link.textContent ?? '', link.getAttribute('href') ?? ''));
  }
  for (const image of Array.from(fragment.querySelectorAll('img'))) {
    const label = `图片：${image.getAttribute('alt')?.trim() || '未命名图片'}`;
    image.replaceWith(plainAddress(label, image.getAttribute('src') ?? '', 'image-address'));
  }
}

function fallbackPlainText(source: string): string {
  const escaped = source
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')
    .replaceAll('\n', '<br>');
  return `<p class="markdown-fallback">${escaped}</p>`;
}

export function renderMarkdown(source: string): string {
  if (!source) return '';
  try {
    const parsed = marked.parse(source, { async: false, gfm: true, breaks: true });
    const template = document.createElement('template');
    // Template contents are inert. Links and images are converted to text before
    // the fragment can be inserted into the live document.
    template.innerHTML = String(parsed);
    replaceExternalResources(template.content);
    return String(DOMPurify.sanitize(template.innerHTML, {
      ALLOWED_TAGS: allowedTags,
      ALLOWED_ATTR: ['class'],
      ALLOW_DATA_ATTR: false,
      ALLOW_ARIA_ATTR: false,
    }));
  } catch {
    return fallbackPlainText(source);
  }
}
