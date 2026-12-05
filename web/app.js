import { language, words as t } from './i18n.js';

const byId = id => document.getElementById(id);
const all = selector => document.querySelectorAll(selector);
const hero = byId('hero');
const history = byId('history');
const detail = byId('detail');
const main = document.querySelector('main');
const search = byId('search');
const searchToggle = byId('search-toggle');
const copyDock = byId('copy-dock');
const pasteDialog = byId('paste-dialog');
const pasteForm = byId('paste-form');
const pasteInput = byId('paste-input');
const pasteImage = byId('paste-image');
const clipSheet = byId('clip-sheet');
const devicesSheet = byId('devices-sheet');
const settingsSheet = byId('settings-sheet');
const pauseBanner = byId('pause-banner');
const pauseOptions = byId('pause-options');
const pauseActive = byId('pause-active');
const pauseStatus = byId('pause-status');
const pauseError = byId('pause-error');
const pauseButtons = all('[data-pause], [data-resume]');
const themeOptions = all('input[name="theme"]');
const narrow = matchMedia('(max-width: 899px)');
const wide = matchMedia('(min-width: 1100px)');
const dark = matchMedia('(prefers-color-scheme: dark)');
const ns = 'http://www.w3.org/2000/svg';
const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
const relative = new Intl.RelativeTimeFormat(language, { numeric: 'auto', style: 'short' });
const statusMessages = {
  400: t.badInput, 403: t.forbidden, 404: t.missing, 409: t.pinLimit,
  413: t.tooLarge, 415: t.badInput, 429: t.rateLimit, 507: t.storageFull,
};
const pauseTime = new Intl.DateTimeFormat(language, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const minute = 60_000;
const COPIED_FOR = 1600;

let clips = [];
let devices = [];
let me;
let view = 'all';
let loaded = false;
let offline = false;
let heroID;
let heroBody;
let selectedID;
let followLatest = true;
let previousItems = [];
let copied = { id: undefined, until: 0 };
let stagedImage;
let sending = false;
let pausedUntil;
let pauseTimer;
let changingPause = false;
let pauseReadFailed = false;
const messageTimers = new Map();

document.documentElement.lang = language;
for (const el of all('[data-word]')) el.textContent = t[el.dataset.word];
for (const el of all('[data-label]')) el.setAttribute('aria-label', t[el.dataset.label]);
for (const el of all('[data-placeholder]')) el.placeholder = t[el.dataset.placeholder];
byId('shortcut').textContent = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K';
nameButton(searchToggle, t.search);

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

function button(iconName, label, classes, { text = false, control, onClick } = {}) {
  const el = element('button', classes);
  el.type = 'button';
  if (text) el.append(icon(iconName), element('span', '', label));
  else {
    nameButton(el, label);
    el.append(icon(iconName));
  }
  if (control) el.dataset.control = control;
  el.addEventListener('click', event => {
    event.stopPropagation();
    onClick(el);
  });
  return el;
}

function notify(id, message) {
  const target = byId(id);
  target.textContent = message;
  clearTimeout(messageTimers.get(id));
  messageTimers.set(id, setTimeout(() => { target.textContent = ''; }, 4000));
}

function announce(message) {
  const region = byId('announce');
  region.textContent = '';
  setTimeout(() => { region.textContent = message; }, 50);
}

function report(error) {
  const message = error.message || t.requestFailed;
  if (pasteDialog.open) byId('paste-error').textContent = message;
  else notify('error', message);
}

async function api(path, options) {
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error(t.unreachable);
  }
  if (!response.ok) {
    if (response.status === 400) {
      const body = await response.json().catch(() => null);
      if (body?.code === 'imageDimensions') throw new Error(t.imageDimensions);
    }
    throw new Error(statusMessages[response.status] || t.requestFailed);
  }
  return response;
}

function ago(date) {
  const seconds = Math.round((Date.parse(date) - Date.now()) / 1000);
  if (seconds > -10) return relative.format(0, 'second');
  if (seconds > -60) return relative.format(seconds, 'second');
  if (seconds > -3600) return relative.format(Math.round(seconds / 60), 'minute');
  if (seconds > -86400) return relative.format(Math.round(seconds / 3600), 'hour');
  return relative.format(Math.round(seconds / 86400), 'day');
}

function formatSize(bytes) {
  return bytes >= 1024 * 1024 ? number.format(bytes / (1024 * 1024)) + ' MiB'
    : bytes >= 1024 ? number.format(bytes / 1024) + ' KiB' : number.format(bytes) + ' B';
}

function linkURL(item) {
  if (item.kind !== 'text' || !/^https?:\/\/\S+$/i.test(item.text.trim())) return undefined;
  try {
    return new URL(item.text.trim());
  } catch {
    return undefined;
  }
}

function isLink(item) {
  return Boolean(linkURL(item));
}

function describe(item) {
  return item.kind === 'image' ? `${t.image} · ${item.mime.split('/')[1].toUpperCase()} · ${formatSize(item.size)}` : item.text;
}

function openLink(item, classes) {
  const open = element('a', classes);
  open.href = item.text.trim();
  open.target = '_blank';
  open.rel = 'noopener noreferrer';
  open.dataset.control = item.id + ':open';
  open.append(icon('open'), element('span', '', t.open));
  return open;
}

function deviceIcon(os = '') {
  return /ios|ipados|android/i.test(os) ? 'phone' : 'laptop';
}

function itemURL(item, suffix = '') {
  return '/api/clips/' + encodeURIComponent(item.id) + suffix;
}

function isMine(item) {
  return Boolean(me && item.source && item.source.node === me.node);
}

function deliveryStatus(item) {
  if (isMine(item)) {
    const others = item.delivered.filter(node => node !== me.node).length;
    return others ? t.deliveredTo(others) : t.fromHere;
  }
  return me && item.delivered.includes(me.node) ? t.copiedHere : '';
}

function justCopied(item) {
  return copied.id === item.id && Date.now() < copied.until;
}

function timeLabel(item) {
  const el = element('span', 'when', ago(item.createdAt));
  el.dataset.created = item.createdAt;
  return el;
}

/* Latest clip */

function heroMessage(item, query) {
  if (!loaded) return element('p', 'hero-wait', offline ? t.unreachable : t.loading);
  if (query) return element('p', 'hero-wait', t.noMatches(query));
  if (view === 'pinned') return element('p', 'hero-wait', t.noPins);
  const box = element('div', 'hero-empty');
  box.append(element('strong', '', t.emptyTitle), element('p', '', narrow.matches ? t.emptyHelp : t.emptyHelpWide));
  return box;
}

function heroContent(item) {
  const body = element('div', 'hero-body arrive');
  if (item.kind === 'image') {
    const preview = element('img', 'hero-image');
    preview.src = itemURL(item, '/blob');
    preview.alt = describe(item);
    body.append(preview);
  } else if (isLink(item)) {
    const url = linkURL(item);
    const text = element('p', 'hero-text is-link');
    const rest = url.pathname === '/' && !url.search && !url.hash ? '' : url.pathname + url.search + url.hash;
    text.append(element('span', '', url.host), element('span', 'path', rest));
    body.append(text);
  } else {
    body.append(element('p', 'hero-text', item.text));
  }
  return body;
}

function showHero(item, query) {
  hero.setAttribute('aria-busy', String(!loaded));
  copyDock.disabled = !item;
  copyDock.onclick = item ? () => copy(item, copyDock) : null;
  showCopied(copyDock, item && justCopied(item), t.copyLatest);
  if (!item) {
    heroID = undefined;
    heroBody = undefined;
    hero.replaceChildren(heroMessage(item, query));
    return;
  }
  if (item.id !== heroID) {
    heroBody = heroContent(item);
    heroID = item.id;
  }

  const source = element('div', 'hero-source');
  source.append(icon(deviceIcon(item.source.os)), element('span', 'name', isMine(item) ? t.you : item.source.node), timeLabel(item));
  source.append(button('more', t.more, 'icon-button more', { control: item.id + ':more', onClick: () => openClipSheet(item) }));

  const foot = element('div', 'hero-foot');
  const copyButton = button('copy', t.copy, 'button primary', { text: true, control: item.id + ':copy', onClick: el => copy(item, el) });
  showCopied(copyButton, justCopied(item), t.copy);
  foot.append(copyButton);
  if (isLink(item)) foot.append(openLink(item, 'button secondary keep'));
  foot.append(button('pin', item.pinned ? t.unpin : t.pin, 'button secondary', {
    text: true, control: item.id + ':pin', onClick: el => mutate(item, '/pin', item.pinned ? 'DELETE' : 'POST', el),
  }));
  const status = deliveryStatus(item);
  if (status) {
    const line = element('p', 'status');
    if (!isMine(item) || status !== t.fromHere) line.append(icon('check'));
    line.append(status);
    foot.append(line);
  }
  // Keep the preview mounted so refreshes do not replay its entrance.
  if (heroBody.parentNode === hero) {
    hero.querySelector('.hero-source').replaceWith(source);
    hero.querySelector('.hero-foot').replaceWith(foot);
  } else {
    hero.replaceChildren(source, heroBody, foot);
  }
}

function showCopied(el, done, label) {
  el.classList.toggle('done', Boolean(done));
  const text = el.querySelector('span');
  if (text) text.textContent = done ? t.copied : label;
  const use = el.querySelector('use');
  if (use) use.setAttribute('href', '/icons/ui.svg#' + (done ? 'check' : 'copy'));
}

/* Selected clip */

function detailContent(item) {
  const content = element('div', 'detail-content');
  content.dataset.clip = item.id;
  const body = element('div', 'detail-body');
  if (item.kind === 'image') {
    body.classList.add('detail-image');
    const image = element('img');
    image.alt = describe(item);
    image.addEventListener('load', () => {
      const size = content.querySelector('.detail-size');
      size.textContent = detailSize(item, image);
      size.title = size.textContent;
    }, { once: true });
    image.src = itemURL(item, '/blob');
    body.append(image);
  } else {
    const text = element('p', '', isLink(item) ? item.text.trim() : item.text);
    body.tabIndex = 0;
    body.setAttribute('role', 'group');
    body.setAttribute('aria-label', t.clipDetail);
    body.dataset.control = item.id + ':body';
    body.append(text);
  }
  const delivery = element('section', 'detail-delivery');
  delivery.setAttribute('aria-label', t.delivery);
  content.append(element('header', 'detail-source'), body, element('div', 'detail-actions'), delivery);
  return content;
}

function detailSize(item, image) {
  if (item.kind === 'image') {
    const size = formatSize(item.size);
    return image?.naturalWidth ? `${number.format(image.naturalWidth)} × ${number.format(image.naturalHeight)} px · ${size}` : size;
  }
  let length = 0;
  for (const character of item.text) length++;
  return t.characters(number.format(length), length);
}

function showDelivery(item) {
  const delivery = detail.querySelector('.detail-delivery');
  const source = item.source.node;
  const recipients = devices.filter(device => device.name !== source);
  const list = element('ul');
  for (const device of recipients) {
    const delivered = item.delivered.includes(device.name);
    const row = element('li', delivered ? 'is-delivered' : '');
    const mark = element('span', 'recipient-mark');
    mark.append(delivered ? icon('check') : element('span', 'dot' + (device.online ? ' online' : '')));
    row.append(mark, element('span', 'recipient', device.isSelf ? t.you : device.name),
      element('span', 'recipient-status', delivered ? t.copied : device.online ? t.pending : t.offlineDevice));
    list.append(row);
  }
  const title = element('h2', 'detail-delivery-title', isMine(item) ? t.fromHere : t.deliveryTitle);
  delivery.replaceChildren(title, list);
  delivery.hidden = !recipients.length && !isMine(item);
}

function showDetail(item, query) {
  detail.setAttribute('aria-busy', String(!loaded));
  if (!item) {
    const empty = element('div', 'detail-empty');
    empty.append(heroMessage(item, query));
    detail.replaceChildren(empty);
    return;
  }
  if (detail.firstElementChild?.dataset.clip !== item.id) {
    detail.replaceChildren(detailContent(item));
    detail.scrollTop = 0;
  }
  const time = timeLabel(item);
  time.title = new Date(item.createdAt).toLocaleString(language);
  const name = element('span', 'name', isMine(item) ? t.you : item.source.node);
  name.title = name.textContent;
  const size = element('span', 'detail-size', detailSize(item, detail.querySelector('img')));
  size.title = size.textContent;
  detail.querySelector('.detail-source').replaceChildren(icon(deviceIcon(item.source.os)), name, time, size);

  const copyButton = button('copy', t.copy, 'button primary detail-copy', {
    text: true, control: item.id + ':detail-copy', onClick: el => copy(item, el),
  });
  const key = element('kbd', '', '↵');
  key.setAttribute('aria-hidden', 'true');
  copyButton.setAttribute('aria-keyshortcuts', 'Enter');
  copyButton.append(key);
  showCopied(copyButton, justCopied(item), t.copy);
  const pin = button('pin', item.pinned ? t.unpin : t.pin, 'button secondary detail-pin', {
    text: true, control: item.id + ':detail-pin', onClick: el => mutate(item, '/pin', item.pinned ? 'DELETE' : 'POST', el),
  });
  const remove = button('delete', t.delete, 'button secondary detail-delete', {
    text: true, control: item.id + ':detail-delete', onClick: el => mutate(item, '', 'DELETE', el),
  });
  const links = isLink(item) ? [openLink(item, 'button secondary detail-open')] : [];
  detail.querySelector('.detail-actions').replaceChildren(copyButton, ...links, pin, remove);
  showDelivery(item);
}

/* History */

function kindBox(item) {
  const box = element('span', 'kind');
  if (justCopied(item)) {
    box.classList.add('done');
    box.append(icon('check'));
  } else if (item.kind === 'image') {
    const thumb = element('img');
    thumb.src = itemURL(item, '/blob');
    thumb.alt = '';
    thumb.loading = 'lazy';
    box.append(thumb);
  } else {
    box.append(icon(isLink(item) ? 'link' : 'text'));
  }
  return box;
}

function row(item) {
  const el = element('li', 'row');
  const label = describe(item);
  const copyArea = element('button', 'row-main');
  copyArea.type = 'button';
  copyArea.dataset.control = item.id + (wide.matches ? ':select' : ':copy');
  copyArea.setAttribute('aria-label', wide.matches ? label.trim().slice(0, 120) || t.clipDetail : t.copyItem(label.slice(0, 120)));
  const text = element('span', 'row-text');
  const meta = element('span', 'row-meta');
  meta.append(icon(deviceIcon(item.source.os)), element('span', '', isMine(item) ? t.you : item.source.node), '·', timeLabel(item));
  if (item.pinned) meta.append(icon('pin'));
  text.append(element('span', 'row-label', label), meta);
  copyArea.append(kindBox(item), text);
  const actions = element('div', 'row-actions');
  if (wide.matches) {
    copyArea.setAttribute('aria-pressed', String(item.id === selectedID));
    copyArea.addEventListener('click', () => selectRow(item, copyArea));
    const copyAction = button('copy', t.copy, 'icon-button', { control: item.id + ':row-copy', onClick: el => copy(item, el) });
    showCopied(copyAction, justCopied(item), t.copy);
    nameButton(copyAction, justCopied(item) ? t.copied : t.copy);
    copyArea.addEventListener('dblclick', () => copy(item, copyAction));
    actions.append(copyAction);
  } else {
    copyArea.addEventListener('click', () => copy(item, copyArea));
  }
  actions.append(
    button('pin', item.pinned ? t.unpin : t.pin, 'icon-button', {
      control: item.id + ':pin', onClick: el => mutate(item, '/pin', item.pinned ? 'DELETE' : 'POST', el),
    }),
    button('delete', t.delete, 'icon-button', { control: item.id + ':delete', onClick: el => mutate(item, '', 'DELETE', el) }),
  );
  const more = button('more', t.more, 'icon-button more', { control: item.id + ':more', onClick: () => openClipSheet(item) });
  el.append(copyArea, actions, more);
  return el;
}

function currentItems() {
  const query = search.value.trim();
  const needle = query.toLocaleLowerCase(language);
  const items = clips.filter(item => (view === 'all' || item.pinned) &&
    (!needle || [describe(item), item.source.node].some(value => value.toLocaleLowerCase(language).includes(needle))));
  return { items, query };
}

function reconcileSelection(items, incoming) {
  if (!selectedID) return items[0];
  const selected = items.find(item => item.id === selectedID);
  if (selected) {
    const newFirst = incoming && !previousItems.some(item => item.id === items[0].id);
    return followLatest && newFirst ? items[0] : selected;
  }

  // When the clip disappears from history, prefer its next surviving neighbour.
  if (!clips.some(item => item.id === selectedID)) {
    const index = previousItems.findIndex(item => item.id === selectedID);
    if (index >= 0) {
      const visible = new Map(items.map(item => [item.id, item]));
      const neighbours = [...previousItems.slice(index + 1), ...previousItems.slice(0, index).reverse()];
      return neighbours.map(item => visible.get(item.id)).find(Boolean) || items[0];
    }
  }
  return items[0];
}

function findControl(id) {
  return document.querySelector('[data-control="' + CSS.escape(id) + '"]');
}

function selectRow(item, control) {
  followLatest = item.id === clips[0]?.id;
  control.scrollIntoView({ block: 'nearest' });
  if (item.id === selectedID) return;
  history.querySelector('[aria-pressed="true"]')?.setAttribute('aria-pressed', 'false');
  selectedID = item.id;
  control.setAttribute('aria-pressed', 'true');
  showDetail(item);
}

function render({ incoming = false } = {}) {
  const focus = document.activeElement?.dataset.control;
  for (const el of all('[data-view]')) el.setAttribute('aria-pressed', String(el.dataset.view === view));
  for (const el of all('[data-count="all"]')) el.textContent = loaded ? clips.length : '';
  for (const el of all('[data-count="pinned"]')) el.textContent = loaded ? clips.filter(item => item.pinned).length : '';
  byId('view-title').textContent = view === 'all' ? t.history : t.pinned;
  const { items, query } = currentItems();
  hero.hidden = wide.matches;
  detail.hidden = !wide.matches;
  if (wide.matches) {
    const item = reconcileSelection(items, incoming);
    const changed = selectedID !== item?.id;
    selectedID = item?.id;
    previousItems = items;
    showDetail(item, query);
    history.replaceChildren(...items.map(row));
    if (changed && item) findControl(item.id + ':select').scrollIntoView({ block: 'nearest' });
  } else {
    showHero(items[0], query);
    history.replaceChildren(...items.slice(1).map(row));
  }
  if (focus) {
    const control = findControl(focus);
    // If the focused control is gone (deleted clip), keep keyboard users near it.
    const selected = wide.matches && selectedID ? findControl(selectedID + ':select') : null;
    (control || selected || (narrow.matches ? hero : search)).focus({ preventScroll: true });
  }
}

function renderDevices() {
  const online = devices.filter(device => device.online).length;
  byId('status-dot').classList.toggle('off', offline || online === 0);
  const statusText = offline ? t.offlineDevice : devices.length ? t.onlineCount(online, devices.length) : '';
  byId('status-text').textContent = statusText;
  byId('devices-button').setAttribute('aria-label', statusText ? `${t.devices} · ${statusText}` : t.devices);
  const sorted = [...devices].sort((a, b) => Number(b.isSelf) - Number(a.isSelf) || Number(b.online) - Number(a.online) || a.name.localeCompare(b.name));
  for (const list of all('[data-devices]')) {
    list.replaceChildren(...sorted.map(device => {
      const item = element('li', 'device' + (device.online ? '' : ' is-offline'));
      const status = device.online ? t.online : t.offlineDevice;
      item.title = [device.name, device.os, status].filter(Boolean).join(' · ');
      item.append(icon(deviceIcon(device.os)), element('span', 'device-name', device.name));
      if (device.isSelf) item.append(element('span', 'device-note', t.me));
      const dot = element('span', 'dot' + (device.online ? '' : ' off'));
      dot.setAttribute('role', 'img');
      dot.setAttribute('aria-label', status);
      item.append(dot);
      return item;
    }));
  }
}

/* Data */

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
  const next = await response.json();
  const incoming = next.length > 0 && !clips.some(item => item.id === next[0].id);
  clips = next;
  loaded = true;
  render({ incoming });
});
const refreshDevices = coalesce(async () => {
  devices = await (await api('/api/devices')).json();
  renderDevices();
  const item = wide.matches && previousItems.find(item => item.id === selectedID);
  if (item) showDelivery(item);
});
const refreshIdentity = coalesce(async () => {
  me = await (await api('/api/me')).json();
  if (loaded) render();
});

const refreshPause = coalesce(async () => {
  let state;
  try {
    state = await (await api('/api/pause')).json();
  } catch (error) {
    pauseReadFailed = true;
    renderPause();
    throw error;
  }
  pauseReadFailed = false;
  const wasPaused = !pauseBanner.hidden;
  pausedUntil = Date.parse(state.pausedUntil) || 0;
  renderPause();
  if (wasPaused && pauseBanner.hidden) announce(t.pauseResumed);
  if (!wasPaused && !pauseBanner.hidden) announce(t.pausedUntil(pauseTime.format(pausedUntil)));
});

function setOffline(value) {
  offline = value;
  byId('offline').hidden = !value;
  renderDevices();
  renderPause();
  if (!loaded) render();
}

/* Actions */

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

function lockControl(control) {
  if (control.disabled || control.getAttribute('aria-disabled') === 'true') return;
  // Keep the focused desktop action available for focus restoration after refresh.
  if (wide.matches && control.isConnected) {
    control.setAttribute('aria-disabled', 'true');
    return () => control.removeAttribute('aria-disabled');
  }
  control.disabled = true;
  return () => { control.disabled = false; };
}

async function copy(item, control) {
  const unlock = lockControl(control);
  if (!unlock) return;
  try {
    if (item.kind === 'image') {
      if (!window.ClipboardItem || !navigator.clipboard?.write) throw new Error();
      // Pass a promise so Safari receives the write call within the tap.
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngBlob(item) })]);
    } else {
      await navigator.clipboard.writeText(item.text);
    }
  } catch {
    report(new Error(item.kind === 'image' ? t.imageCopyFailed : t.copyFailed));
    return;
  } finally {
    unlock();
  }
  copied = { id: item.id, until: Date.now() + COPIED_FOR };
  navigator.vibrate?.(10);
  announce(t.copied);
  render();
  setTimeout(() => { if (Date.now() >= copied.until) render(); }, COPIED_FOR + 20);
  try {
    await api(itemURL(item, '/ack'), { method: 'POST' });
    void refreshClips();
  } catch {
    notify('toast', t.ackFailed);
  }
}

async function mutate(item, suffix, method, control) {
  const unlock = control && lockControl(control);
  if (control && !unlock) return;
  try {
    await api(itemURL(item, suffix), { method });
    if (!suffix) notify('toast', t.removed);
    void refreshClips();
  } catch (error) {
    report(error);
  } finally {
    unlock?.();
  }
}

function openClipSheet(item) {
  byId('clip-sheet-title').textContent = describe(item);
  const actions = [];
  const sheetButton = (name, label, onClick, danger) => {
    const el = element('button', 'sheet-row' + (danger ? ' danger' : ''));
    el.type = 'button';
    el.append(icon(name), element('span', '', label));
    el.addEventListener('click', () => {
      clipSheet.close();
      onClick();
    });
    return el;
  };
  actions.push(sheetButton('copy', t.copy, () => copy(item, element('button'))));
  if (isLink(item)) actions.push(sheetButton('open', t.open, () => window.open(item.text.trim(), '_blank', 'noopener,noreferrer')));
  actions.push(sheetButton('pin', item.pinned ? t.unpin : t.pin, () => mutate(item, '/pin', item.pinned ? 'DELETE' : 'POST')));
  actions.push(sheetButton('delete', t.delete, () => mutate(item, '', 'DELETE'), true));
  byId('clip-sheet-actions').replaceChildren(...actions);
  clipSheet.showModal();
  clipSheet.focus();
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
      // Some browsers implement only the text API or need a paste gesture.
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
  for (const el of all('[data-send]')) el.disabled = true;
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
    view = 'all';
    closeSearch();
    notify('toast', t.sent);
    void refreshClips();
    return true;
  } catch (error) {
    report(error);
    return false;
  } finally {
    sending = false;
    for (const el of all('[data-send]')) el.disabled = false;
  }
}

function openPasteBox() {
  pasteInput.value = '';
  stagedImage = undefined;
  pasteImage.hidden = true;
  byId('paste-error').textContent = '';
  pasteDialog.showModal();
  pasteInput.focus();
}

function openSearch() {
  main.classList.add('searching');
  searchToggle.setAttribute('aria-expanded', 'true');
  search.focus();
}

function closeSearch() {
  main.classList.remove('searching');
  searchToggle.setAttribute('aria-expanded', 'false');
  search.value = '';
}

/* Theme */

function renderPause() {
  clearTimeout(pauseTimer);
  const remaining = pausedUntil - Date.now();
  const active = remaining > 0;
  const known = pausedUntil !== undefined;
  const focused = document.activeElement;
  pauseOptions.hidden = !known || active;
  pauseActive.hidden = pauseBanner.hidden = !active;
  pauseStatus.hidden = known;
  pauseStatus.textContent = offline || pauseReadFailed ? t.pauseUnavailable : t.loading;
  for (const control of pauseButtons) {
    control.setAttribute('aria-disabled', String(offline || changingPause));
  }
  if (active) {
    const minutes = Math.ceil(remaining / minute);
    const duration = remaining >= minute ? t.pauseDuration(Math.floor(minutes / 60), minutes % 60) : t.pauseUnderMinute;
    byId('pause-until').textContent = t.pausedUntil(pauseTime.format(pausedUntil));
    byId('pause-remaining').textContent = t.pauseRemaining(duration);
    pauseTimer = setTimeout(renderPause, remaining % minute + 1);
    if (pauseOptions.contains(focused)) pauseActive.querySelector('button').focus();
  } else if (pauseActive.contains(focused)) {
    pauseOptions.querySelector('button').focus();
  } else if (pauseBanner.contains(focused)) {
    Array.from(all('[data-settings]')).find(el => el.getClientRects().length)?.focus();
  }
}

async function changePause(minutes) {
  if (changingPause || offline) return;
  changingPause = true;
  pauseError.textContent = '';
  renderPause();
  try {
    await api('/api/pause', minutes ? {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ minutes }),
    } : { method: 'DELETE' });
    await refreshPause();
  } catch (error) {
    if (settingsSheet.open) pauseError.textContent = error.message;
    else report(error);
  } finally {
    changingPause = false;
    renderPause();
  }
}

function updateTheme() {
  const theme = document.documentElement.dataset.theme;
  const current = theme || (dark.matches ? 'dark' : 'light');
  for (const option of themeOptions) option.checked = option.value === (theme || 'system');
  document.querySelector('meta[name=theme-color]').content = current === 'dark' ? '#141415' : '#fafafa';
}

try {
  const preferred = localStorage.getItem('copyquay-theme');
  if (preferred === 'dark' || preferred === 'light') document.documentElement.dataset.theme = preferred;
} catch {
  // Private browsing may disable storage.
}
updateTheme();
for (const option of themeOptions) {
  option.addEventListener('change', () => {
    const theme = option.value;
    if (theme === 'system') delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = theme;
    try { localStorage.setItem('copyquay-theme', theme); } catch { /* Keep it for this page. */ }
    updateTheme();
  });
}
dark.addEventListener('change', updateTheme);

/* Events */

narrow.addEventListener('change', () => {
  if (search.value) main.classList.add('searching');
  render();
});
wide.addEventListener('change', () => render({ incoming: wide.matches }));
search.addEventListener('input', () => render());
search.addEventListener('keydown', event => {
  if (event.key === 'Escape') {
    closeSearch();
    render();
    if (narrow.matches) searchToggle.focus();
  }
});
searchToggle.addEventListener('click', () => {
  if (main.classList.contains('searching')) {
    closeSearch();
    render();
  } else {
    openSearch();
  }
});
for (const el of all('[data-view]')) {
  el.addEventListener('click', () => {
    view = el.dataset.view;
    render();
  });
}
document.addEventListener('keydown', event => {
  if (document.querySelector('dialog[open]')) return;
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault();
    openSearch();
    search.select();
    return;
  }
  if (!wide.matches || event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey ||
      event.target.closest('input, textarea, select, [contenteditable]')) return;
  const index = previousItems.findIndex(item => item.id === selectedID);
  if (index < 0) return;
  if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
    event.preventDefault();
    const next = index + (event.key === 'ArrowUp' ? -1 : 1);
    const item = previousItems[Math.max(0, Math.min(next, previousItems.length - 1))];
    const control = findControl(item.id + ':select');
    control.focus({ preventScroll: true });
    selectRow(item, control);
  }
  if (event.key === 'Enter' && !event.target.closest('a, button:not(.row-main)')) {
    event.preventDefault();
    void copy(previousItems[index], detail.querySelector('.detail-copy'));
  }
});

byId('devices-button').addEventListener('click', () => {
  devicesSheet.showModal();
  devicesSheet.focus();
});
for (const el of all('[data-settings]')) {
  el.addEventListener('click', () => {
    pauseError.textContent = '';
    settingsSheet.showModal();
    void refreshPause();
  });
}
for (const action of pauseButtons) {
  action.addEventListener('click', () => void changePause(Number(action.dataset.pause)));
}

for (const dialog of [devicesSheet, settingsSheet, clipSheet, pasteDialog]) {
  // A tap on the dimmed backdrop closes the sheet.
  let downOutside = false;
  const outside = event => {
    const box = dialog.getBoundingClientRect();
    return event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom;
  };
  dialog.addEventListener('pointerdown', event => { downOutside = event.target === dialog && outside(event); });
  dialog.addEventListener('click', event => {
    if (downOutside && event.target === dialog && outside(event)) dialog.close();
    downOutside = false;
  });
}
for (const el of all('[data-close]')) el.addEventListener('click', () => el.closest('dialog').close());

for (const el of all('[data-send]')) {
  el.addEventListener('click', async () => {
    let value;
    try { value = await clipboardItem(); } catch { /* Offer manual paste. */ }
    if (value) void sendClip(value);
    else openPasteBox();
  });
}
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
  if (event.target.closest?.('input, textarea')) {
    document.body.classList.remove('dragging');
    return;
  }
  if (!Array.from(event.dataTransfer?.types || []).some(type => ['Files', 'text/plain', 'text/uri-list'].includes(type))) return;
  event.preventDefault();
  document.body.classList.add('dragging');
});
document.addEventListener('dragleave', event => {
  if (!event.relatedTarget) document.body.classList.remove('dragging');
});
document.addEventListener('drop', event => {
  document.body.classList.remove('dragging');
  if (event.target.closest?.('input, textarea')) return;
  const files = Array.from(event.dataTransfer?.files || []);
  if (files.length || event.dataTransfer?.types.includes('Files')) {
    event.preventDefault();
    if (!files.length || files.some(file => !['image/png', 'image/jpeg', 'image/webp'].includes(file.type))) {
      report(new Error(t.badInput));
      return;
    }
    void sendClip(files[0]);
    return;
  }
  const value = clipboardData(event.dataTransfer);
  if (!value) return;
  event.preventDefault();
  void sendClip(value);
});

const stream = new EventSource('/api/events');
stream.onopen = () => {
  setOffline(false);
  void refreshIdentity();
  void refreshClips();
  void refreshDevices();
  void refreshPause();
};
stream.onerror = () => setOffline(true);
for (const event of ['clip', 'pin', 'delete']) stream.addEventListener(event, refreshClips);
stream.addEventListener('devices', refreshDevices);
stream.addEventListener('pause', refreshPause);
window.addEventListener('offline', () => setOffline(true));
setInterval(() => {
  for (const label of all('[data-created]')) label.textContent = ago(label.dataset.created);
}, 15000);

render();
void refreshIdentity();
void refreshClips();
void refreshDevices();
void refreshPause();
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js').catch(() => { /* The live app keeps working. */ });
}
