// Shared pieces of the UI: the base class, navigation, item rows, chips, the
// date field and the toast. Presentation only.
import { LitElement, html, svg, nothing } from 'lit';
import { t, label, fmtDate, fmtTime, fmtAgo, fmtDay } from './i18n.js';
import { store, net, BASE } from './store.js';

export { html, nothing };

// Icons: inline SVG, drawn with the current text colour.
const s1 = (strings) => html`<svg class="icon" viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor"
  stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${svg(strings)}</svg>`;
// Privacy mode: nothing from the past is shown while typing a capture, for
// when the screen is shared. Items the server marks as "not for other eyes"
// (veil) show as a placeholder in lists and on their own page: display
// only, the data is in the browser all the same. Kept per device, so it stays on until switched
// off. The switch is in the title bar; whoever shows something listens.
export const privacy = {
  get on() {
    try { return localStorage.getItem('gtd.private') === '1'; } catch { return false; }
  },
  set(on) {
    try { localStorage.setItem('gtd.private', on ? '1' : '0'); } catch { /* private browsing */ }
    window.dispatchEvent(new CustomEvent('gtd-privacy', { detail: on }));
  },
};

export const icon = {
  capture: s1`<path d="M12 5v14M5 12h14"/>`,
  inbox: s1`<path d="M4 13l2.6-7h10.8L20 13v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1z"/><path d="M4 13h4.5a3.5 3.5 0 0 0 7 0H20"/>`,
  engage: s1`<circle cx="12" cy="12" r="9"/><path d="M8.3 12.4l2.6 2.6 4.8-5.2"/>`,
  projects: s1`<path d="M12 4l8 4-8 4-8-4z"/><path d="M4 12l8 4 8-4"/><path d="M4 16l8 4 8-4"/>`,
  board: s1`<rect x="4" y="5" width="4.4" height="14" rx="1.2"/><rect x="9.8" y="5" width="4.4" height="9" rx="1.2"/><rect x="15.6" y="5" width="4.4" height="11.5" rx="1.2"/>`,
  search: s1`<circle cx="11" cy="11" r="6.2"/><path d="M20 20l-4.4-4.4"/>`,
  areas: s1`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4.6"/><circle cx="12" cy="12" r=".6"/>`,
  settings: s1`<path d="M5 8h8M18.5 8h.5M5 16h.5M11 16h8"/><circle cx="15.8" cy="8" r="2.4"/><circle cx="8.2" cy="16" r="2.4"/>`,
  more: s1`<circle cx="6" cy="12" r="1.1"/><circle cx="12" cy="12" r="1.1"/><circle cx="18" cy="12" r="1.1"/>`,
  notes: s1`<path d="M7 3.5h7.5L19 8v12.5H7z"/><path d="M14 3.5V8h5M10 12.5h6M10 16h6"/>`,
  people: s1`<circle cx="9" cy="9" r="3.2"/><path d="M3.5 19c.6-3.2 2.8-5 5.5-5s4.9 1.8 5.5 5"/><circle cx="16.5" cy="8" r="2.4"/><path d="M16 13.6c2.3.2 4 1.7 4.6 4.4"/>`,
  calendar: s1`<rect x="4" y="5.5" width="16" height="14" rx="2.5"/><path d="M4 10h16M8.5 3.5v4M15.5 3.5v4"/>`,
  agents: s1`<rect x="5" y="8" width="14" height="10" rx="3"/><path d="M12 8V4.5"/><circle cx="12" cy="3.6" r="1.1"/><circle cx="9.4" cy="12.6" r=".9"/><circle cx="14.6" cy="12.6" r=".9"/><path d="M3 12.5v2M21 12.5v2"/>`,
  review: s1`<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.8 4.2v3.6h-3.6"/><path d="M9 12.2l2.2 2.2 3.8-4"/>`,
  back: s1`<path d="M14.5 5.5L8 12l6.5 6.5"/>`,
  eye: s1`<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="2.8"/>`,
  eyeoff: s1`<path d="M4 4l16 16"/><path d="M9.4 5.9A9.6 9.6 0 0 1 12 5.5c6 0 9.5 6.5 9.5 6.5a16 16 0 0 1-2.6 3.4M14.6 17.9a9.3 9.3 0 0 1-2.6.6c-6 0-9.5-6.5-9.5-6.5a16 16 0 0 1 3.6-4.2"/>`,
  mic: s1`<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5.5 11a6.5 6.5 0 0 0 13 0"/><path d="M12 17.5V21"/>`,
  clock: s1`<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`,
  undo: s1`<path d="M8 5L4 9l4 4"/><path d="M4 9h10a6 6 0 0 1 0 12H9"/>`,
  help: s1`<circle cx="12" cy="12" r="9"/><path d="M9.6 9.4a2.5 2.5 0 1 1 3.6 2.3c-.8.4-1.2 1-1.2 1.9"/><circle cx="12" cy="16.8" r=".6"/>`,
  sun: s1`<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4L7 17M17 7l1.4-1.4"/>`,
  moon: s1`<path d="M20 14.4A8 8 0 0 1 9.6 4 8 8 0 1 0 20 14.4z"/>`,
  expand: s1`<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>`,
  camera: s1`<rect x="3" y="7" width="18" height="13" rx="3"/><circle cx="12" cy="13.5" r="3.4"/><path d="M8.6 7l1.5-2.5h3.8L15.4 7"/>`,
  auto: s1`<circle cx="12" cy="12" r="8.2"/><path d="M12 3.8a8.2 8.2 0 0 1 0 16.4z" fill="currentColor" stroke="none"/>`,
  lines: s1`<path d="M5 6h9" stroke-width="2.4"/><path d="M5 11.5h14M5 15.5h14M5 19.5h9"/>`,
  copy: s1`<rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2"/>`,
  trash: s1`<path d="M4.5 7h15"/><path d="M9.5 7V5a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1v2"/><path d="M6.5 7l.9 11.2a2 2 0 0 0 2 1.8h5.2a2 2 0 0 0 2-1.8L17.500 7"/><path d="M10 11v5M14 11v5"/>`,
  clip: s1`<path d="M20 11.6l-7.7 7.7a4.6 4.6 0 0 1-6.5-6.5l8-8a3.1 3.1 0 0 1 4.4 4.4l-7.9 7.9a1.55 1.55 0 0 1-2.2-2.2l7.2-7.2"/>`,
};

// View is the base of every screen: light DOM (one global stylesheet), and a
// reload() that runs on entry and whenever data changed.
//
// A screen that names properties in `static keep` finds them as it left them
// when the user comes back to it (Back): its tab, its filters, what was
// folded. They are stored with the browser's history entry, so the browser's
// own Back button restores them too. The scroll position is the app's job.
export class View extends LitElement {
  createRenderRoot() { return this; }
  connectedCallback() {
    super.connectedCallback();
    const keep = this.constructor.keep;
    const kept = history.state?.view;
    if (keep && kept) for (const k of keep) if (k in kept) this[k] = kept[k];
    this._changed = () => this.reload?.();
    this._pending = () => this.requestUpdate(); // something done offline waits to be sent
    window.addEventListener('gtd-pending', this._pending);
    this._veil = () => this.requestUpdate(); // the Privacy switch: what is veiled changes its face
    window.addEventListener('gtd-privacy', this._veil);
    this._leave = () => {
      if (!keep) return;
      history.replaceState({ ...history.state, view: Object.fromEntries(keep.map((k) => [k, this[k]])) }, '');
    };
    window.addEventListener('gtd-changed', this._changed);
    window.addEventListener('gtd-leave', this._leave);
    this.reload?.();
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener('gtd-changed', this._changed);
    window.removeEventListener('gtd-pending', this._pending);
    window.removeEventListener('gtd-privacy', this._veil);
    window.removeEventListener('gtd-leave', this._leave);
  }
  // run performs a user action and shows a failure as a toast.
  async run(action) {
    try {
      return await action();
    } catch (e) {
      // Without a connection a screen may ask for several things that are
      // not on this device: it says so once, not once for each.
      const missing = e.message === 'net.not_kept' || e.message === 'net.not_offline';
      if (missing && net.told) return undefined;
      if (missing) net.told = true;
      toast(t(e.message) + (e.what && !missing ? ` [${e.what}]` : ''), true); // what: the request that got no answer
      return undefined;
    }
  }
}

// go navigates to an app path such as "/inbox" or "/i/<id>".
// The screen being left stores what it wants to find again (View.keep) and
// where it was scrolled to, in its own history entry.
export function go(path) {
  window.dispatchEvent(new Event('gtd-leave'));
  history.replaceState({ ...history.state, scroll: window.scrollY }, '');
  history.pushState({ inApp: true }, '', BASE + path);
  window.dispatchEvent(new PopStateEvent('popstate'));
}

// back returns to the screen the user came from, as they left it. Opened
// directly (a bookmark, a link from outside), it goes to fallback.
export function back(fallback) {
  if (history.state?.inApp) history.back();
  else go(fallback);
}

// toast shows a short message. action adds one button, e.g. Undo.
// rel turns an app path into a link relative to the page's <base href>.
export const rel = (path) => path.replace(/^\//, '') || './';

// appPath is the current location as an app path, without the base.
export const appPath = () => location.pathname.slice(BASE.length) || '/';

// pastedFiles returns the files of a paste or a drop. A screenshot from the
// clipboard comes as "image.png": it gets a name with the time, so that
// several of them can be told apart.
export function pastedFiles(data) {
  const pad = (n) => String(n).padStart(2, '0');
  const d = new Date();
  const stamp = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`;
  return [...(data?.files || [])].map((f, i) => (/^image\.\w+$/.test(f.name)
    ? new File([f], `pasted-${stamp}${i ? '-' + (i + 1) : ''}.${f.name.split('.').pop()}`, { type: f.type }) : f));
}

// fileChips lists files that wait to be captured, an image with a small
// preview, each with a button to take it out again.
// copyButton copies a text to the clipboard: Markdown to paste elsewhere.
export function copyButton(text, cls = '') {
  return html`<button type="button" class="iconbtn copy ${cls}" title=${t('action.copy')} aria-label=${t('action.copy')}
    @click=${async (e) => {
    e.preventDefault(); e.stopPropagation();
    try { await navigator.clipboard.writeText(typeof text === 'function' ? text() : text); toast(t('done.copied')); } catch { toast(t('action.copy_failed')); }
  }}>${icon.copy}</button>`;
}

export function fileChips(files, remove) {
  return files.map((f, i) => html`
    <span class="chip file">${f.type.startsWith('image/') ? html`<img alt="" src=${URL.createObjectURL(f)} @load=${(e) => URL.revokeObjectURL(e.target.src)}>` : nothing}${f.name}
      <button type="button" class="x" aria-label=${t('action.remove')} @click=${() => remove(i)}>×</button></span>`);
}

// who shows the other end of a hand-over by name: another user of this
// server is stored as "@id" and shown as they are called; a linked server
// keeps its name.
export function who(name) {
  if (!name || !name.startsWith('@')) return name;
  return store.me?.names?.[name.slice(1)] || name.slice(1);
}

// The logo, in the server's own colours if it has any (config.yaml).
export function logo(size) {
  const look = store.me?.look || {};
  const fg = look.logo || '#fff';
  return html`<svg class="logo" viewBox="0 0 32 32" width=${size} height=${size} aria-hidden="true">
    <rect width="32" height="32" rx="9" fill=${look.logo_bg || '#7c4dff'}></rect>
    <circle cx="11.2" cy="9.4" r="1.7" fill=${fg}></circle><circle cx="20.8" cy="9.4" r="1.7" fill=${fg}></circle>
    <path d="M9 18.8l4.6 4.6 9.2-8.8" fill="none" stroke=${fg} stroke-width="3" stroke-linecap="round" stroke-linejoin="round"></path></svg>`;
}

export function toast(message, isError, action) {
  window.dispatchEvent(new CustomEvent('gtd-toast', { detail: { message, isError, action } }));
}

export const stateChip = (state) => html`<span class="chip state s-${state}">${t('state.' + state)}</span>`;

export function contextLabel(key) {
  if (!key) return '';
  if (key.startsWith('agenda:')) return `${t('context.agenda')} · ${key.slice(7)}`;
  const known = ['errands', 'calls', 'computer', 'home', 'office', 'anywhere'];
  return known.includes(key) ? t('context.' + key) : key;
}

// veiled says whether an item shows as a placeholder right now: the server
// said it is not for other eyes, and the Privacy switch is on.
export const veiled = (b) => !!b?.veil && privacy.on;

// shown is an item's title as it may be shown right now.
export const shown = (b) => (veiled(b) ? t('item.redacted') : b.title);

// tierChip is the small chip of an item's restriction, where the server
// says lists show it.
export const tierChip = (b) => (b.tier_chip ? html`<span class="chip tier t-${b.tier}">${t('restrict.' + b.tier)}</span>` : nothing);

// meta renders the chips under an item title.
export function meta(b, opts = {}) {
  if (veiled(b)) {
    // With Privacy on: its state and dates, and nothing that names anyone.
    return html`
      ${opts.state ? stateChip(b.state) : nothing}
      ${b.back ? html`<span class="chip back back-${b.back}">${t('back.' + b.back)}</span>` : nothing}
      ${b.due ? html`<span class="chip due">${t('item.due', { date: fmtDate(b.due) })}</span>` : nothing}
      ${b.target ? html`<span class="chip ${b.slipping ? 'slipping' : 'target'}">${t('item.target', { date: fmtDate(b.target) })}</span>` : nothing}
      ${b.deferred ? html`<span class="chip deferred">${t('item.deferred', { date: fmtDate(b.defer_until) + (b.defer_time ? ', ' + b.defer_time : '') })}</span>` : nothing}`;
  }
  return html`
    ${opts.state ? stateChip(b.state) : nothing}
    ${b.back ? html`<span class="chip back back-${b.back}">${t('back.' + b.back)}</span>` : nothing}
    ${tierChip(b)}
    ${b.project_title && !opts.noProject ? html`<span class="chip project">${b.project_title}</span>` : nothing}
    ${opts.noAlso ? nothing : (b.also_for_list || []).map((p) => html`<span class="chip project also" title=${t('item.also_for_hint', { title: p.title })}>+ ${p.title}</span>`)}
    ${b.area_title && opts.area ? html`<span class="chip">${b.area_title}</span>` : nothing}
    ${opts.area ? (b.more_area_list || []).map((a) => html`<span class="chip">${a.title}</span>`) : nothing}
    ${b.context ? html`<span class="chip context">${contextLabel(b.context)}</span>` : nothing}
    ${b.owner && b.owner !== store.me.user.id ? html`<span class="chip owner">${b.owner}</span>` : nothing}
    ${b.from_link ? html`<span class="chip owner">${t('item.from_link', { name: who(b.from_link) })}</span>` : nothing}
    ${b.confidential ? html`<span class="chip confidential">${t('note.confidential')}</span>` : nothing}
    ${b.waiting_on && !opts.noWhom ? html`<span class="chip waiting">${t('item.waiting_on', { name: b.waiting_on })}</span>` : nothing}
    ${b.due ? html`<span class="chip due">${t('item.due', { date: fmtDate(b.due) })}</span>` : nothing}
    ${b.target ? html`<span class="chip ${b.slipping ? 'slipping' : 'target'}">${t('item.target', { date: fmtDate(b.target) })}</span>` : nothing}
    ${b.deferred ? html`<span class="chip deferred">${t('item.deferred', { date: fmtDate(b.defer_until) + (b.defer_time ? ', ' + b.defer_time : '') })}</span>` : nothing}
    ${b.unblocked ? html`<span class="chip unblocked">${t('item.unblocked')}</span>` : nothing}
    ${b.resurfaced ? html`<span class="chip unblocked">${t('item.resurfaced')}</span>` : nothing}
    ${(b.waits_for || []).map((w) => html`<span class="chip waits">${t('item.waits_for', { title: w.title })}${w.owner ? ` (${w.owner})` : ''}</span>`)}
    ${b.repeat ? html`<span class="chip repeat">↻ ${t('item.repeats')}</span>` : nothing}
    ${b.time ? html`<span class="chip">${t('time.' + b.time)}</span>` : nothing}
    ${b.energy ? html`<span class="chip">${t('energy.' + b.energy)}</span>` : nothing}
    ${(b.badges || []).map((x) => html`<span class="chip badge">${x.split(':').slice(1).join(':')}</span>`)}
    ${b.attachments ? html`<span class="chip">${t('item.files', { n: b.attachments })}</span>` : nothing}
    ${b.rollup ? html`
      <span class="chip">${b.rollup.done}/${b.rollup.total}</span>
      ${b.state === 'active' && !b.rollup.alive ? rests(b.rollup) : nothing}
      ${b.rollup.slipping ? html`<span class="chip slipping">${t('project.slipping')}</span>` : nothing}` : nothing}`;
}

// rests is the chip of an active project without a next action of its own:
// "stuck", or, if a project it builds on is moving, a quiet "moves with …".
// Which of the two it is, the server says (rollup.rests).
export function rests(rollup) {
  return rollup.rests?.length
    ? html`<span class="chip rests" title=${t('project.rests_hint')}>${t('project.rests', { title: rollup.rests.map((f) => f.title).join(', ') })}</span>`
    : html`<span class="chip stuck">${t('project.stuck')}</span>`;
}

// ages says when an item last changed, as an age, and when it was first
// created. The exact times are in the tooltip.
export function ages(b) {
  const untouched = Math.abs(new Date(b.updated) - new Date(b.created)) < 60000;
  return html`<span class="when" title=${t('item.ages_exact', { updated: fmtTime(b.updated), created: fmtTime(b.created) })}>
    ${untouched ? t('item.created_ago', { ago: fmtAgo(b.created) })
      : t('item.changed_created', { ago: fmtAgo(b.updated), date: fmtDay(b.created) })}</span>`;
}

// row is an item in a list. It links to the item's page.
export function row(b, opts = {}) {
  return html`
    <div class="row kind-${b.kind} ${store.pending.done.has(b.id) ? 'done-pending' : ''}" data-id=${b.id} tabindex="0">
      <span class="mark" data-kind=${b.kind} data-state=${b.state}></span>
      <a class="row-main" href=${rel(opts.href || '/i/' + b.id)}>
        <span class="title">${shown(b)}</span>
        <span class="meta">${store.pending.done.has(b.id) ? html`<span class="chip unsent">${t('offline.done_unsent')}</span>` : nothing}${meta(b, opts)}${opts.ages ? ages(b) : nothing}</span>
      </a>
      ${opts.actions ? html`<span class="row-actions">${opts.actions}</span>` : nothing}
    </div>`;
}

// chips renders a single-choice (or multi-choice) chip group.
// marked, if given, are the values that have something behind them: they
// are drawn filled, the others plain.
export function chips(options, selected, onPick, marked) {
  const sel = [].concat(selected || []);
  return html`<div class="chips">${options.map((o) => html`
    <button type="button" class="chip pick ${sel.includes(o.value) ? 'on' : ''} ${marked?.includes(o.value) ? 'has' : ''}" data-value=${o.value} @click=${() => onPick(o.value)}>${label(o)}</button>`)}</div>`;
}

// dateField is a date input with the server's presets (tomorrow, next week…).
export function dateField(value, onChange, presets = store.me.presets) {
  return html`
    <div class="datefield">
      <input type="date" .value=${value || ''} @change=${(e) => onChange(e.target.value)}>
      ${chips(presets, value, (v) => onChange(v === value ? '' : v))}
      ${value ? html`<button type="button" class="link" @click=${() => onChange('')}>${t('action.clear')}</button>` : nothing}
    </div>`;
}

// timeField is a time of day behind a button: most dates need none.
export function timeField(value, onChange) {
  const open = (e) => {
    const input = e.target.closest('.timefield').querySelector('input');
    input.hidden = false;
    e.target.hidden = true;
    input.focus();
    input.showPicker?.();
  };
  return html`
    <div class="timefield">
      <button type="button" ?hidden=${!!value} @click=${open}>${icon.clock} ${t('action.add_time')}</button>
      <input type="time" ?hidden=${!value} .value=${value || ''} aria-label=${t('field.defer_time')} @change=${(e) => onChange(e.target.value)}>
      ${value ? html`<button type="button" class="link" @click=${() => onChange('')}>${t('action.clear')}</button>` : nothing}
    </div>`;
}

// select renders a <select> over [{id|value, title|text|label}] with an empty entry.
export function select(options, value, onChange, none) {
  return html`
    <select @change=${(e) => onChange(e.target.value)}>
      ${none === undefined ? nothing : html`<option value="" ?selected=${!value}>${none}</option>`}
      ${options.map((o) => {
        const v = o.id ?? o.value;
        return html`<option value=${v} ?selected=${v === value}>${o.title ?? label(o)}</option>`;
      })}
    </select>`;
}
