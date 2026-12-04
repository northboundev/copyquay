import { language, words as t } from './i18n.js';

const byId = id => document.getElementById(id);
const hero = byId('hero');
const history = byId('history');
const search = byId('search');
const historyTab = byId('history-tab');
const pinnedTab = byId('pinned-tab');
const theme = byId('theme');
const send = byId('send');
const pasteDialog = byId('paste-dialog');
const pasteForm = byId('paste-form');
const pasteInput = byId('paste-input');
const pasteImage = byId('paste-image');
const narrow = matchMedia('(max-width: 899px)');
const dark = matchMedia('(prefers-color-scheme: dark)');
const ns = 'http://www.w3.org/2000/svg';
const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
const statusMessages = { 400: t.badInput, 403: t.forbidden, 404: t.missing, 413: t.tooLarge, 415: t.badInput, 429: t.rateLimit };

let clips = [];
let me;
let pinned = false;
let loaded = false;
let lastHeroID;
let heroContent;
let stagedImage;
let sending = false;
let offline = false;
const messageTimers = new Map();

document.documentElement.lang = language;
for (const el of document.querySelectorAll('[data-word]')) el.textContent = t[el.dataset.word];
for (const el of document.querySelectorAll('[data-label]')) el.setAttribute('aria-label', t[el.dataset.label]);
for (const el of document.querySelectorAll('[data-placeholder]')) el.placeholder = t[el.dataset.placeholder];
byId('shortcut').textContent = navigator.platform.startsWith('Mac') ? '⌘K' : 'Ctrl K';

function element(tag, classes, text) {
  const el = document.createElement(tag);
  if (classes) el.className = classes;
  if (text !== undefined) el.textContent = text;
  return el;
}

function icon(name) {
  const svg = document.createElementNS(ns, 'svg');
  const use = document.createElementNS(ns, 'use');
  svg.setAttribute('class', 'icon');
  svg.setAttribute('aria-hidden', 'true');
  use.setAttribute('href', '/icons/ui.svg#' + name);
  svg.append(use);
  return svg;
}

function nameButton(button, label) {
  button.title = label;
  button.setAttribute('aria-label', label);
}

function action(name, label, style, text, callback) {
  const button = element('button', style);
  button.type = 'button';
  nameButton(button, label);
  button.append(icon(name));
  if (text) button.append(label);
  button.addEventListener('click', () => callback(button));
  return button;
}

function notify(id, message) {
  const target = byId(id);
  target.textContent = message;
  clearTimeout(messageTimers.get(id));
  messageTimers.set(id, setTimeout(() => { target.textContent = ''; }, 4800));
}

function report(error) {
  notify(pasteDialog.open ? 'paste-error' : 'error', error.message || t.requestFailed);
}

async function api(path, options) {
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error(t.unreachable);
  }
  if (!response.ok) throw new Error(statusMessages[response.status] || t.requestFailed);
  return response;
}

function formatTime(date) {
  const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(date)) / 1000));
  if (seconds < 5) return t.justNow;
  if (seconds < 60) return t.second(seconds);
  if (seconds < 3600) return t.minute(Math.floor(seconds / 60));
  if (seconds < 86400) return t.hour(Math.floor(seconds / 3600));
  return t.day(Math.floor(seconds / 86400));
}

function formatSize(bytes) {
  return bytes >= 1024 * 1024 ? number.format(bytes / (1024 * 1024)) + ' MiB'
    : bytes >= 1024 ? number.format(bytes / 1024) + ' KiB' : number.format(bytes) + ' B';
}

function describe(item) {
  return item.kind === 'image' ? `${t.image} · ${item.mime.split('/')[1].toUpperCase()} · ${formatSize(item.size)}` : item.text;
}

function meta(item, dot = false) {
  const el = element('span', 'meta');
  if (dot) el.append(element('span', 'dot'));
  const label = element('span', 'meta-text');
  label.dataset.node = item.source.node;
  label.dataset.created = item.createdAt;
  label.textContent = `${item.source.node} · ${formatTime(item.createdAt)}`;
  el.append(label);
  return el;
}

function itemURL(item, suffix = '') {
  return '/api/clips/' + encodeURIComponent(item.id) + suffix;
}

function delivery(item) {
  const mine = me && item.source && item.source.node === me.node;
  if (!mine) return me && item.delivered.includes(me.node) ? t.ready : t.incoming;
  const others = item.delivered.filter(node => node !== me.node).length;
  return others ? t.delivered(others) : t.sent;
}

function showHero(item, filtered) {
  hero.setAttribute('aria-busy', String(!loaded));
  hero.classList.toggle('has-clip', Boolean(item));
  if (!item) {
    lastHeroID = undefined;
    heroContent = undefined;
    const message = element('p', 'empty');
    if (!loaded) message.textContent = offline ? t.unreachable : t.loading;
    else if (filtered || pinned) message.textContent = filtered ? t.noMatches : t.noPins;
    else message.append(element('strong', '', t.emptyTitle), t.emptyHelp);
    hero.replaceChildren(message);
    return;
  }
  if (item.id !== lastHeroID) {
    heroContent = element('div', 'hero-content arrive');
    if (item.kind === 'image') {
      const preview = element('img', 'hero-image');
      preview.src = itemURL(item, '/blob');
      preview.alt = describe(item);
      heroContent.append(preview);
    } else {
      heroContent.append(element('p', 'hero-text', item.text));
    }
    lastHeroID = item.id;
  }
  const heading = element('div', 'hero-heading');
  heading.append(meta(item, true));
  const actions = element('div', 'actions');
  actions.append(copyButton(item, true));
  if (narrow.matches) heading.append(pinButton(item, false));
  else actions.append(pinButton(item, true));

  // Keep the preview mounted when a delivery or pin update refreshes the card.
  if (heroContent.parentNode === hero) {
    hero.firstElementChild.replaceWith(heading);
    heroContent.nextElementSibling.replaceWith(element('p', 'delivery', delivery(item)));
    hero.lastElementChild.replaceWith(actions);
  } else {
    hero.replaceChildren(heading, heroContent, element('p', 'delivery', delivery(item)), actions);
  }
}

function copyButton(item, prominent) {
  const label = prominent && narrow.matches ? t.copyHere : t.copy;
  const button = action('copy', label, prominent ? 'button primary' : 'icon-button', prominent,
    button => copy(item, button));
  button.dataset.control = item.id + ':copy';
  return button;
}

function pinButton(item, prominent) {
  const button = action('pin', item.pinned ? t.unpin : t.pin,
    prominent ? 'button secondary' : 'icon-button', prominent,
    button => mutate(item, '/pin', item.pinned ? 'DELETE' : 'POST', button));
  button.setAttribute('aria-pressed', String(item.pinned));
  button.dataset.control = item.id + ':pin';
  return button;
}

function row(item) {
  const el = element('li', 'row');
  const kind = item.kind === 'image' ? 'image' : /^https?:\/\/\S+$/i.test(item.text) ? 'link' : 'text';
  const actions = element('div', 'row-actions');
  const remove = action('delete', t.delete, 'icon-button', false, button => mutate(item, '', 'DELETE', button));
  remove.dataset.control = item.id + ':delete';
  actions.append(copyButton(item, false), pinButton(item, false), remove);
  el.append(icon(kind), element('span', 'row-label', describe(item)), meta(item), actions);
  return el;
}

function renderClips() {
  const focus = document.activeElement?.dataset.control;
  historyTab.setAttribute('aria-pressed', String(!pinned));
  pinnedTab.setAttribute('aria-pressed', String(pinned));
  byId('history-count').textContent = loaded ? clips.length : '';
  byId('pin-count').textContent = loaded ? clips.filter(item => item.pinned).length : '';
  const query = search.value.trim().toLocaleLowerCase(language);
  const items = clips.filter(item => (!pinned || item.pinned) &&
    (!query || [describe(item), item.source.node].some(value => value.toLocaleLowerCase(language).includes(query))));
  showHero(items[0], Boolean(query));
  history.replaceChildren(...items.slice(1).map(row));
  if (focus) {
    const control = document.querySelector('[data-control="' + CSS.escape(focus) + '"]');
    (control || search).focus({ preventScroll: true });
  }
}

function renderDevices(devices) {
  const count = devices.filter(device => device.online).length;
  const onlineCount = byId('online-count');
  onlineCount.textContent = t.onlineCount(count);
  onlineCount.dataset.online = String(count > 0);
  byId('device-count').textContent = devices.length;
  for (const id of ['devices-wide', 'devices-narrow']) {
    const list = byId(id);
    list.replaceChildren(...devices.map(device => {
      const row = element('li', 'device' + (device.online ? '' : ' offline-device'));
      const label = element('span', 'device-name', device.name);
      const status = device.online ? t.online : t.offlineDevice;
      row.title = [device.name, device.os, status].filter(Boolean).join(' · ');
      row.setAttribute('aria-label', row.title + (device.isSelf ? ' · ' + t.you : ''));
      row.append(element('span', 'dot' + (device.online ? '' : ' off')), label);
      if (device.isSelf) row.append(element('span', 'count', t.you));
      return row;
    }));
  }
}

function coalesce(task) {
  let running = false;
  let queued = false;
  return async () => {
    queued = true;
    if (running) return;
    running = true;
    try {
      while (queued) {
        queued = false;
        try {
          await task();
        } catch (error) {
          if (!offline) report(error);
        }
      }
    } finally {
      running = false;
    }
  };
}

const refreshClips = coalesce(async () => {
  const response = await api('/api/clips?limit=2147483647');
  clips = await response.json();
  loaded = true;
  renderClips();
});
const refreshDevices = coalesce(async () => {
  const response = await api('/api/devices');
  renderDevices(await response.json());
});
const refreshIdentity = coalesce(async () => {
  me = await (await api('/api/me')).json();
  byId('current-device').textContent = me.node;
  if (loaded) renderClips();
});

function setOffline(value) {
  offline = value;
  byId('offline').hidden = !value;
  if (!loaded) renderClips();
}

async function pngBlob(item) {
  const blob = await (await api(itemURL(item, '/blob'))).blob();
  if (blob.type === 'image/png') return blob;
  const bitmap = await createImageBitmap(blob);
  try {
    const canvas = element('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    canvas.getContext('2d').drawImage(bitmap, 0, 0);
    const png = await new Promise(resolve => canvas.toBlob(resolve, 'image/png'));
    if (!png) throw new Error(t.imageCopyFailed);
    return png;
  } finally {
    bitmap.close();
  }
}

async function copy(item, button) {
  button.disabled = true;
  try {
    if (item.kind === 'image') {
      if (!window.ClipboardItem || !navigator.clipboard?.write) throw new Error();
      // Pass a promise so Safari receives the write call within the click gesture.
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngBlob(item) })]);
    } else {
      await navigator.clipboard.writeText(item.text);
    }
  } catch {
    report(new Error(item.kind === 'image' ? t.imageCopyFailed : t.copyFailed));
    button.disabled = false;
    return;
  }
  try {
    await api(itemURL(item, '/ack'), { method: 'POST' });
    notify('toast', t.copied);
    void refreshClips();
  } catch {
    notify('toast', t.ackFailed);
  } finally {
    button.disabled = false;
  }
}

async function mutate(item, suffix, method, button) {
  button.disabled = true;
  try {
    await api(itemURL(item, suffix), { method });
    if (!suffix) notify('toast', t.removed);
    void refreshClips();
  } catch (error) {
    report(error);
  } finally {
    button.disabled = false;
  }
}

function clipboardData(data) {
  const image = Array.from(data?.files || []).find(file => file.type.startsWith('image/'));
  return image || data?.getData('text/plain') || data?.getData('text/uri-list') || '';
}

async function clipboardItem() {
  if (navigator.clipboard?.read) {
    try {
      const items = await navigator.clipboard.read();
      for (const item of items) {
        const mime = item.types.find(type => type.startsWith('image/'));
        if (mime) return await item.getType(mime);
        if (item.types.includes('text/plain')) return await (await item.getType('text/plain')).text();
      }
    } catch {
      // Some browsers implement only the text API or require a paste gesture.
    }
  }
  return navigator.clipboard?.readText ? await navigator.clipboard.readText() : '';
}

async function sendClip(value) {
  if (sending) return false;
  if (!value) {
    report(new Error(t.emptyPaste));
    return false;
  }
  sending = true;
  send.disabled = true;
  try {
    if (typeof value === 'string') {
      await api('/api/clips', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ kind: 'text', text: value }),
      });
    } else {
      const form = new FormData();
      form.append('files', value, value.name || 'clipboard-image');
      await api('/api/clips', { method: 'POST', body: form });
    }
    pinned = false;
    search.value = '';
    notify('toast', t.sent);
    void refreshClips();
    return true;
  } catch (error) {
    report(error);
    return false;
  } finally {
    sending = false;
    send.disabled = false;
  }
}

function openPasteBox() {
  pasteInput.value = '';
  stagedImage = undefined;
  pasteImage.hidden = true;
  byId('paste-error').textContent = '';
  pasteDialog.showModal();
}

function updateTheme() {
  const effective = document.documentElement.dataset.theme || (dark.matches ? 'dark' : 'light');
  nameButton(theme, effective === 'dark' ? t.useLight : t.useDark);
  theme.replaceChildren(icon(effective === 'dark' ? 'sun' : 'moon'));
  document.querySelector('meta[name=theme-color]').content = effective === 'dark' ? '#141415' : '#fafafa';
}

try {
  const preferred = localStorage.getItem('copyquay-theme');
  if (preferred === 'dark' || preferred === 'light') document.documentElement.dataset.theme = preferred;
} catch {
  // Private or restricted browsing may disable storage.
}
updateTheme();
theme.addEventListener('click', () => {
  const current = document.documentElement.dataset.theme || (dark.matches ? 'dark' : 'light');
  const next = current === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = next;
  try { localStorage.setItem('copyquay-theme', next); } catch { /* Keep it for this page. */ }
  updateTheme();
});
dark.addEventListener('change', updateTheme);
narrow.addEventListener('change', renderClips);
search.addEventListener('input', renderClips);
historyTab.addEventListener('click', () => { pinned = false; renderClips(); });
pinnedTab.addEventListener('click', () => { pinned = true; renderClips(); });
document.addEventListener('keydown', event => {
  if (!pasteDialog.open && (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault();
    search.focus();
    search.select();
  }
});

send.addEventListener('click', async () => {
  let value;
  try { value = await clipboardItem(); } catch { /* Offer manual paste. */ }
  if (value) void sendClip(value);
  else openPasteBox();
});
byId('paste-cancel').addEventListener('click', () => pasteDialog.close());
pasteInput.addEventListener('input', () => {
  stagedImage = undefined;
  pasteImage.hidden = true;
});
pasteForm.addEventListener('submit', async event => {
  event.preventDefault();
  if (await sendClip(stagedImage || pasteInput.value)) pasteDialog.close();
});

document.addEventListener('paste', event => {
  const value = clipboardData(event.clipboardData);
  if (!value) return;
  if (pasteDialog.open) {
    if (typeof value === 'string') return;
    event.preventDefault();
    stagedImage = value;
    pasteInput.value = '';
    pasteImage.textContent = t.pastedImage;
    pasteImage.hidden = false;
  } else if (!event.target.closest?.('input, textarea, [contenteditable]')) {
    event.preventDefault();
    void sendClip(value);
  }
});

document.addEventListener('dragover', event => {
  if (!Array.from(event.dataTransfer?.types || []).some(type => ['Files', 'text/plain', 'text/uri-list'].includes(type))) return;
  event.preventDefault();
  document.body.classList.add('dragging');
});
document.addEventListener('dragleave', event => {
  if (!event.relatedTarget) document.body.classList.remove('dragging');
});
document.addEventListener('drop', event => {
  document.body.classList.remove('dragging');
  const value = clipboardData(event.dataTransfer);
  if (!value && !event.dataTransfer?.files.length) return;
  event.preventDefault();
  if (value) void sendClip(value);
  else report(new Error(t.badInput));
});

const stream = new EventSource('/api/events');
stream.onopen = () => {
  setOffline(false);
  void refreshIdentity();
  void refreshClips();
  void refreshDevices();
};
stream.onerror = () => setOffline(true);
for (const event of ['clip', 'pin', 'delete']) stream.addEventListener(event, refreshClips);
stream.addEventListener('devices', refreshDevices);
window.addEventListener('offline', () => setOffline(true));
setInterval(() => {
  for (const label of document.querySelectorAll('[data-created]')) {
    label.textContent = `${label.dataset.node} · ${formatTime(label.dataset.created)}`;
  }
}, 15000);

void refreshIdentity();
void refreshClips();
void refreshDevices();
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js').catch(() => { /* The live app remains usable. */ });
}
