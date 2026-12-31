'use strict';

// Shared controls. Native <select> and browser dialogs are not allowed in ytu.

function uiIcon(name, size = 18) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const use = document.createElementNS(svg.namespaceURI, 'use');
  svg.setAttribute('class', 'icon');
  svg.setAttribute('width', size);
  svg.setAttribute('height', size);
  svg.setAttribute('aria-hidden', 'true');
  use.setAttribute('href', '#i-' + name);
  svg.append(use);
  return svg;
}

// Wraps a checkbox in the rounded tick box from the design.
function uiTick(input) {
  const box = document.createElement('span');
  box.className = 'tick';
  input.type = 'checkbox';
  box.append(input, uiIcon('tick', 22));
  return box;
}

// options: [value, label, icon?]. CSS moves the thumb to the pressed button.
function uiSegment(label, options, value, change) {
  const group = document.createElement('div');
  group.className = 'fmt';
  group.setAttribute('role', 'group');
  group.setAttribute('aria-label', label);
  group.style.setProperty('--c', options.length);
  const thumb = document.createElement('span');
  thumb.className = 'thumb';
  thumb.setAttribute('aria-hidden', 'true');
  group.append(thumb);
  for (const [key, title, glyph] of options) {
    const button = document.createElement('button');
    button.type = 'button';
    button.value = key;
    if (glyph) button.append(uiIcon(glyph, 16));
    button.append(title);
    button.setAttribute('aria-pressed', String(key === value));
    button.addEventListener('click', () => {
      if (button.getAttribute('aria-pressed') === 'true') return;
      group.querySelectorAll('button').forEach(item => item.setAttribute('aria-pressed', String(item === button)));
      change(key);
    });
    group.append(button);
  }
  return group;
}

let selectCount = 0;

// A select-only combobox. Focus stays on the button; the list opens in the top layer.
function uiSelect(root, { label = '', icon, options = [], value, change = () => {} }) {
  const button = document.createElement('button');
  const text = document.createElement('span');
  const list = document.createElement('div');
  let current = value, active = 0, watching;
  root.classList.add('sel');
  button.type = 'button';
  button.className = 'selb';
  button.setAttribute('role', 'combobox');
  button.setAttribute('aria-haspopup', 'listbox');
  button.setAttribute('aria-expanded', 'false');
  text.className = 'selt';
  if (icon) button.append(uiIcon(icon, 16));
  button.append(text, uiIcon('chevron', 16));
  list.id = 'select-list-' + ++selectCount;
  list.className = 'selp';
  list.popover = 'auto';
  list.setAttribute('role', 'listbox');
  button.setAttribute('aria-controls', list.id);
  button.popoverTargetElement = list;
  root.replaceChildren(button, list);

  function mark(index) {
    active = Math.max(0, Math.min(options.length - 1, index));
    [...list.children].forEach((item, position) => item.classList.toggle('at', position === active));
    if (list.children[active]) button.setAttribute('aria-activedescendant', list.children[active].id);
    list.children[active]?.scrollIntoView({ block: 'nearest' });
  }

  function render() {
    text.textContent = options.find(([key]) => key === current)?.[1] || '';
    button.setAttribute('aria-label', label);
    list.setAttribute('aria-label', label);
    list.replaceChildren(...options.map(([key, title, glyph], index) => {
      const item = document.createElement('div');
      item.id = list.id + '-' + index;
      item.setAttribute('role', 'option');
      item.setAttribute('aria-selected', String(key === current));
      if (glyph) item.append(uiIcon(glyph, 16));
      const name = document.createElement('span');
      name.textContent = title;
      item.append(name, uiIcon('check', 16));
      item.addEventListener('pointermove', () => mark(index));
      item.addEventListener('click', () => pick(index));
      return item;
    }));
  }

  function pick(index) {
    list.hidePopover();
    const next = options[index][0];
    if (next === current) return;
    current = next;
    render();
    change(next);
  }

  function place() {
    const box = button.getBoundingClientRect();
    list.style.minWidth = box.width + 'px';
    const { width, height } = list.getBoundingClientRect();
    const below = box.bottom + 6 + height <= innerHeight - 8;
    list.style.top = Math.max(8, below ? box.bottom + 6 : box.top - 6 - height) + 'px';
    list.style.left = Math.max(8, Math.min(box.left, innerWidth - width - 8)) + 'px';
  }

  list.addEventListener('beforetoggle', event => {
    button.setAttribute('aria-expanded', String(event.newState === 'open'));
    // Set before the async toggle event, so it cannot undo a key pressed right after opening.
    if (event.newState === 'open') active = options.findIndex(([key]) => key === current);
  });
  list.addEventListener('toggle', event => {
    const open = event.newState === 'open';
    watching?.abort();
    if (!open) { button.removeAttribute('aria-activedescendant'); return; }
    place();
    mark(active);
    watching = new AbortController();
    const { signal } = watching;
    addEventListener('scroll', scrolled => { if (scrolled.target !== list) list.hidePopover(); }, { capture: true, signal });
    addEventListener('resize', () => list.hidePopover(), { signal });
  });

  button.addEventListener('keydown', event => {
    const open = list.matches(':popover-open');
    const last = options.length - 1;
    const target = { ArrowDown: active + 1, ArrowUp: active - 1, Home: 0, End: last }[event.key];
    if (target !== undefined) {
      event.preventDefault();
      if (open) mark(target);
      else list.showPopover();
    } else if (open && (event.key === 'Enter' || event.key === ' ')) {
      event.preventDefault();
      pick(active);
    } else if (open && event.key === 'Tab') list.hidePopover();
    else if (event.key.length === 1 && event.key !== ' ' && !event.ctrlKey && !event.metaKey) {
      const letter = event.key.toLocaleLowerCase();
      const order = options.map((_, index) => (active + 1 + index) % options.length);
      const match = order.find(index => options[index][1].toLocaleLowerCase().startsWith(letter));
      if (match === undefined) return;
      if (!open) list.showPopover();
      mark(match);
    }
  });

  render();
  return {
    root,
    get value() { return current; },
    set value(next) { current = next; render(); },
    set disabled(off) { button.disabled = off; },
    update(next) { ({ label = label, options = options } = next); render(); },
  };
}

// The app's only notification. Messages may carry one action, such as Undo.
let toastTimer;
function showToast(message, type = 'success', { detail = '', action, invoke, id = '', duration = action ? 8000 : 4000 } = {}) {
  document.querySelector('.toast')?.remove();
  clearTimeout(toastTimer);
  const toast = document.createElement('div');
  toast.className = 'toast glass toast-' + type + (type === 'error' ? ' bad' : '');
  toast.id = id;
  toast.setAttribute('role', type === 'error' ? 'alert' : 'status');
  const words = document.createElement('div');
  const title = document.createElement('b');
  title.textContent = message;
  words.append(title);
  if (detail) {
    const more = document.createElement('p');
    more.textContent = detail;
    words.append(more);
  }
  toast.append(words);
  if (action) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'gh sm';
    button.textContent = action;
    button.addEventListener('click', () => { button.disabled = true; invoke(toast); });
    toast.append(button);
  }
  const close = document.createElement('button');
  close.type = 'button';
  close.className = 'ib';
  close.setAttribute('aria-label', t('music.close_notice'));
  close.append(uiIcon('close', 20));
  close.addEventListener('click', () => toast.remove());
  toast.append(close);
  // Everything outside an open modal dialog is inert and covered.
  (document.querySelector('dialog[open]') || document.querySelector('.foot')).append(toast);
  toastTimer = setTimeout(() => toast.remove(), duration);
}
