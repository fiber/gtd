// Engage: what can I do now? (SPEC §5.3) The questions are remembered per
// device. The server filters and orders; this file shows at most 7.
import { store } from './store.js';
import { t, fmtAgo } from './i18n.js';
import './day.js';
import './agents.js';
import { View, html, nothing, row, chips, select, toast, shown, go } from './widgets.js';
import { contactCard } from './contacts.js';

const KEY = 'gtd.engage';
const TIMES = ['5m', '15m', '30m', '1h', '2h+'].map((v) => ({ value: v, label: 'time.' + v }));
const ENERGIES = ['low', 'med', 'high'].map((v) => ({ value: v, label: 'energy.' + v }));

// mark is the proposed value of a field the action still lacks, for the chips' dot.
const mark = (proposed, b, field) => (proposed?.[b.id]?.[field] && !b[field] ? [proposed[b.id][field]] : []);
// some counts the listed actions that have a proposal.
const some = (proposed, items) => (proposed ? items.filter((b) => proposed[b.id]).length : 0);

class Engage extends View {
  static keep = ['tab', 'all', 'hidden', 'every', 'placed'];
  static properties = {
    tab: { state: true }, answers: { state: true }, data: { state: true }, all: { state: true },
    hidden: { state: true }, menu: { state: true }, focus: { state: true }, every: { state: true }, placed: { state: true }, proposed: { state: true }, asking: { state: true }, agentsWaiting: { state: true },
  };

  constructor() {
    super();
    this.tab = '';
    this.hidden = [];
    this.placed = [];
    try {
      this.answers = JSON.parse(localStorage.getItem(KEY)) || {};
    } catch {
      this.answers = {};
    }
    this.answers = { context: [], time: '', energy: '', area: '', ...this.answers };
  }

  async reload() {
    if (this.tab === 'agents') { // the tab shows the agents' own list
      this.data = { items: [] };
      try { this.agentsWaiting = (await store.agents()).waiting; } catch { /* the list says so itself */ }
      return;
    }
    const a = this.answers;
    const params = this.tab === 'place' ? { tab: 'place', keep: this.placed.join(',') }
      : this.tab ? { tab: this.tab } : { context: a.context, time: a.time, energy: a.energy, area: a.area, all: this.every ? '1' : '', group: '1', limit: this.all ? '' : 7 };
    this.data = await this.run(() => store.engage(params));
    // An area remembered on this device that is gone (merged, retired, moved
    // to another server) must not go on narrowing the list to nothing.
    const d = this.data;
    if (d && !this.tab && a.area && a.area !== 'none' && !(d.areas || []).some((x) => x.id === a.area)) return this.answer('area', '');
    // The same for a remembered place whose chip is gone (a person removed
    // from the list, a context renamed): it could not even be unselected.
    const gone = d && !this.tab ? a.context.filter((c) => !(d.contexts || []).some((o) => o.value === c)) : [];
    if (gone.length) {
      this.answers = { ...a, context: a.context.filter((c) => !gone.includes(c)) };
      localStorage.setItem(KEY, JSON.stringify(this.answers));
      return this.reload();
    }
  }

  answer(key, value) {
    const a = { ...this.answers };
    if (key === 'context') {
      a.context = a.context.includes(value) ? a.context.filter((c) => c !== value) : [...a.context, value];
    } else if (key === 'area') {
      a.area = value;
    } else {
      a[key] = a[key] === value ? '' : value; // tap again to skip the question
    }
    this.answers = a;
    localStorage.setItem(KEY, JSON.stringify(a));
    this.reload();
  }

  setTab(tab) {
    this.tab = tab;
    this.all = false;
    this.placed = [];
    this.proposed = null;
    this.data = null;
    this.reload();
  }

  // AI, on request: proposals for place, time and energy. They are only
  // marked on the chips; nothing is stored until the user accepts.
  async suggest() {
    this.asking = true;
    const res = await this.run(() => store.suggestLabels());
    this.asking = false;
    if (!res) return;
    this.proposed = res.labels;
    const n = Object.keys(res.labels).length;
    toast(t(n ? 'engage.suggested' : 'engage.suggested_none', { n }) + (res.skipped ? ' ' + t('engage.suggest_skipped', { n: res.skipped }) : ''));
  }

  // accept stores what was proposed for the given actions, where they still lack it.
  async accept(list) {
    for (const b of list) {
      const p = this.proposed?.[b.id];
      if (!p) continue;
      const changes = Object.fromEntries(['context', 'time', 'energy'].filter((f) => p[f] && !b[f]).map((f) => [f, p[f]]));
      if (!this.placed.includes(b.id)) this.placed = [...this.placed, b.id];
      const rest = { ...this.proposed };
      delete rest[b.id];
      this.proposed = rest;
      if (Object.keys(changes).length) await this.run(() => store.patch(b, changes));
    }
  }

  // The pass that gives actions a place, a time and an energy: one tap each.
  // An action stays on the list for the rest of the pass once it has a place.
  async place(b, field, value) {
    if (!this.placed.includes(b.id)) this.placed = [...this.placed, b.id];
    await this.run(() => store.patch(b, { [field]: b[field] === value ? '' : value }));
  }

  placing(d) {
    return html`
      <header class="bar"><h1>${t('engage.place_title')}</h1>
        <span class="buttons">
          ${store.me.ai?.on && d?.items.some((b) => !b.context) ? html`<button ?disabled=${this.asking} title=${t('engage.suggest_hint', { model: store.me.ai.name })}
            @click=${() => this.suggest()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('engage.suggest')}</button>` : nothing}
          ${d && some(this.proposed, d.items) > 1 ? html`<button @click=${() => this.accept(d.items)}>${t('engage.accept_all', { n: some(this.proposed, d.items) })}</button>` : nothing}
          <button class="primary" @click=${() => this.setTab('')}>${t('engage.place_done')}</button></span></header>
      <p class="notice">${t(this.proposed && Object.keys(this.proposed).length ? 'engage.place_proposed' : 'engage.place_why')}</p>
      ${!d ? nothing : d.items.length ? d.items.map((b) => html`
        <div class="row placing" data-id=${b.id} @click=${(e) => { if (!e.target.closest('button, a, input, select, label')) go('/i/' + b.id); }}>
          <a class="row-main" href=${'i/' + b.id}><span class="title">${shown(b)}</span>
            ${b.project_title ? html`<span class="meta"><span class="chip project">${b.project_title}</span></span>` : nothing}</a>
          <div class="questions">
            <div><label>${t('field.context')}</label>${chips(d.places[b.space] || [], b.context, (v) => this.place(b, 'context', v), mark(this.proposed, b, 'context'))}</div>
            <div><label>${t('field.time')}</label>${chips(TIMES, b.time, (v) => this.place(b, 'time', v), mark(this.proposed, b, 'time'))}</div>
            <div><label>${t('field.energy')}</label>${chips(ENERGIES, b.energy, (v) => this.place(b, 'energy', v), mark(this.proposed, b, 'energy'))}</div>
            ${this.proposed?.[b.id] ? html`<button class="accept" @click=${() => this.accept([b])}>${t('engage.accept')}</button>` : nothing}
          </div>
        </div>`) : html`<p class="empty">${t('engage.place_empty')}</p>`}`;
  }

  async done(b) {
    await this.run(async () => {
      const res = await store.transition(b, 'done');
      toast(t(res.queued ? 'offline.done_kept' : 'engage.done_toast'));
    });
  }

  async defer(b, date) {
    this.menu = null;
    await this.run(() => store.patch(b, { defer_until: date }));
  }

  actions(b) {
    return html`
      ${b.more ? html`<a class="chip link more" href=${'p/' + b.project} title=${t('engage.more_project_hint')}>${t('engage.more_project', { n: b.more })}</a>` : nothing}
      <button data-done @click=${() => this.done(b)}>${t('action.done')}</button>
      <button @click=${() => { this.menu = this.menu === b.id ? null : b.id; }}>${t('action.defer')}</button>
      <button @click=${() => { this.hidden = [...this.hidden, b.id]; }}>${t('action.not_now')}</button>
      <button @click=${() => { this.focus = b; }}>${t('action.focus')}</button>
      ${this.menu === b.id ? html`<div class="menu">${chips(store.me.presets, '', (d) => this.defer(b, d))}</div>` : nothing}`;
  }

  // What came back from whoever it waited for: the user closes it here, or
  // opens it to look.
  close(b) {
    return html`<button data-done @click=${() => this.done(b)}>${t('action.done')}</button>`;
  }

  // Waiting for: a heading where the next person begins. The server names
  // whom each entry waits for and keeps a person's entries together.
  // The heading of a group of next actions: the area, and the project if
  // they are in one. The server has put what belongs together together.
  heading(b, list, i) {
    const key = (x) => (x.place_area || '') + '\u0000' + (x.place_project || '');
    if (i > 0 && key(list[i - 1]) === key(b)) return nothing;
    return html`<h2 class="whom place">
      <span class="area">${b.place_area || t('done.no_area')}</span>
      ${b.place_project ? html`<a class="project" href=${'p/' + b.place_project}>${b.project_title}</a>` : nothing}</h2>`;
  }

  // The heading of a group in Waiting for, as the server grouped it: a
  // person (their page), one of the user's agents (the Agents page), or the
  // source of signals, such as "gerrit".
  whom(b, list, i) {
    const g = (x) => (x.back ? '\u0000' : x.whom_group || ''); // what came back is one group, first
    if (i && g(list[i - 1]) === g(b)) return nothing;
    const n = list.filter((x) => g(x) === g(b)).length;
    if (b.back) return html`<h2 class="whom back">${t('engage.back')} <span class="n">${n}</span></h2><p class="hint">${t('engage.back_hint')}</p>`;
    return html`<h2 class="whom">${b.signal ? g(b) : b.whom_agent ? html`<a href="agents">✦ ${g(b)}</a>`
      : g(b) ? html`<a href=${'people/' + encodeURIComponent(g(b))} title=${t('people.open', { name: g(b) })}>${g(b)}</a>` : t('engage.whom_none')}
      <span class="n">${n}</span></h2>`;
  }

  render() {
    if (this.focus) {
      return html`<gtd-focus .brief=${this.focus} @exit=${() => { this.focus = null; this.reload(); }}></gtd-focus>`;
    }
    const d = this.data;
    if (this.tab === 'place') return this.placing(d);
    const tabs = [['', 'engage.tab.next'], ['today', 'engage.tab.today'], ['waiting', 'engage.tab.waiting'], ['dates', 'engage.tab.dates'], ['agents', 'nav.agents']];
    const needs = this.agentsWaiting ?? document.querySelector('gtd-app')?.agentsWaiting; // agents that need the user
    const items = (d?.items || []).filter((b) => !this.hidden.includes(b.id));
    if (d?.back !== undefined) this.back = d.back; // kept across the tabs that do not say
    const back = this.back;
    const shown = items; // the server cuts the next actions to the most pressing seven
    return html`
      <header class="bar"><h1>${t('nav.engage')}</h1><a class="button" href="people">${t('people.title')}</a></header>
      <div class="tabs">${tabs.map(([k, label]) => html`
        <button class=${this.tab === k ? 'on' : ''} @click=${() => this.setTab(k)}>${t(label)}${k === 'agents' && needs ? html` <span class="count">${needs}</span>` : nothing}${k === 'waiting' && back ? html` <span class="count" title=${t('engage.back')}>${back}</span>` : nothing}</button>`)}</div>
      ${this.tab === 'agents' ? html`<gtd-agents embedded></gtd-agents>` : nothing}
      ${this.tab ? nothing : html`
        <div class="questions">
          <div><label>${t('engage.where')}</label>${chips(d?.contexts || [], this.answers.context, (v) => this.answer('context', v), d?.active?.context || [])}</div>
          <div><label>${t('engage.time')}</label>${chips(TIMES, this.answers.time, (v) => this.answer('time', v), d?.active?.time || [])}</div>
          <div><label>${t('engage.energy')}</label>${chips(ENERGIES, this.answers.energy, (v) => this.answer('energy', v), d?.active?.energy || [])}</div>
          ${d?.areas?.length || this.answers.area ? html`<div class=${this.answers.area ? 'narrowed' : ''}><label>${t('field.area')}</label>
            ${select([...(d?.areas || []), { id: 'none', title: t('done.no_area') }], this.answers.area, (v) => this.answer('area', v), t('board.all_areas'))}</div>` : nothing}
        </div>
        ${this.answers.context.filter((c) => c.startsWith('agenda:')).map((c) => html`
          <a class="button agenda-link" href=${'people/' + encodeURIComponent(c.slice(7))}>${t('people.open', { name: c.slice(7) })}</a>`)}
        ${d?.unplaced ? html`<p class="notice unplaced"><span>${t(d.unplaced === 1 ? 'engage.unplaced_one' : 'engage.unplaced', { n: d.unplaced })}</span>
          <button @click=${() => this.setTab('place')}>${t('engage.place_go')}</button></p>` : nothing}`}
      ${this.tab === '' || this.tab === 'today' ? (d?.flags || []).map((f) => html`
        <p class="notice flag"><span>⚑ ${f.key.startsWith('link:')
          ? html`${f.count ? html`<b>${f.count}</b> ${t('flags.link_next', { name: f.text })}` : nothing}${f.count && f.inbox ? ' · ' : ''}${
            f.inbox ? html`<b>${f.inbox}</b> ${t(f.count ? 'flags.link_inbox' : 'flags.link_inbox_only', { name: f.text })}` : nothing}`
          : html`<b>${f.count}</b> ${f.text || f.key}`} <small>${f.text && !f.key.startsWith('link:') ? f.key + ' · ' : ''}${t('flags.as_of', { time: fmtAgo(f.at) })}</small></span>
          ${f.url ? html`<a class="button" href=${f.url} target="_blank" rel="noopener">${t('flags.open')}</a>` : nothing}</p>`) : nothing}
      ${this.tab === 'today' ? html`<gtd-day></gtd-day>` : nothing}
      ${!d || this.tab === 'agents' ? nothing : shown.length ? shown.map((b, i) => html`${this.tab === 'waiting' ? this.whom(b, shown, i) : this.tab === '' ? this.heading(b, shown, i) : nothing}${row(b, { state: !!this.tab, noProject: this.tab === '', noWhom: this.tab === 'waiting' && !b.signal && !b.back, actions: b.back ? this.close(b) : this.tab && this.tab !== 'today' ? null : this.actions(b) })}${this.tab === 'waiting' && b.said ? html`<p class="agent-said">${b.said}</p>` : nothing}`)
        : html`<p class="empty">${t(this.tab === 'today' ? 'engage.empty_today' : this.tab ? 'engage.empty_tab' : 'engage.empty')}</p>`}
      ${!this.tab && d?.rest ? html`
        <button class="show-more" @click=${() => { this.all = true; this.reload(); }}>${t('engage.more', { n: d.rest })}</button>` : nothing}
      ${!this.tab && d && (this.every || items.some((b) => b.more)) ? html`
        <p class="hint">${t(this.every ? 'engage.every_on' : 'engage.every_off')}
          <button class="link" @click=${() => { this.every = !this.every; this.reload(); }}>${t(this.every ? 'engage.every_hide' : 'engage.every_show')}</button></p>` : nothing}`;
  }
}
customElements.define('gtd-engage', Engage);

// Focus mode: one action on screen, its notes and attachments, a timer, and a
// single capture field whose captures go to the inbox silently (D-02).
class Focus extends View {
  static properties = { brief: {}, item: { state: true }, seconds: { state: true }, captured: { state: true } };

  connectedCallback() {
    super.connectedCallback();
    this.seconds = 0;
    this._timer = setInterval(() => { this.seconds += 1; }, 1000);
    this._esc = (e) => { if (e.key === 'Escape') this.exit(); };
    document.addEventListener('keydown', this._esc);
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    clearInterval(this._timer);
    document.removeEventListener('keydown', this._esc);
  }

  async reload() {
    this.item = await this.run(() => store.item(this.brief.id));
  }

  exit() { this.dispatchEvent(new CustomEvent('exit')); }

  async done() {
    await this.run(() => store.transition(this.item, 'done'));
    this.exit();
  }

  async capture(e) {
    if (e.key !== 'Enter' || !e.target.value.trim()) return;
    const text = e.target.value;
    e.target.value = '';
    await this.run(() => store.capture(text));
    this.captured = (this.captured || 0) + 1;
  }

  render() {
    const it = this.item;
    if (!it) return nothing;
    const clock = `${Math.floor(this.seconds / 60)}:${String(this.seconds % 60).padStart(2, '0')}`;
    return html`
      <section class="focus">
        <p class="timer">${clock}</p>
        <h1>${shown(it)}</h1>
        ${it.project_title ? html`<p class="subject">${it.project_title}</p>` : nothing}
        ${contactCard(it.contact_card)}
        <div class="body" .innerHTML=${it.body_html}></div>
        <div class="atts">${(it.attachments || []).map((a) => (a.mime || '').startsWith('image/')
          ? html`<img class="att" src=${'api/v1/att/' + a.sha256} alt=${a.name}>`
          : html`<a class="chip file" href=${'api/v1/att/' + a.sha256} download=${a.name}>${a.name}</a>`)}</div>
        <div class="buttons">
          <button class="primary" @click=${() => this.done()}>${t('action.done')}</button>
          <button @click=${() => this.exit()}>${t('action.exit')}</button>
        </div>
        <input class="focus-capture" type="text" placeholder=${t('focus.capture')} @keydown=${(e) => this.capture(e)}>
        ${this.captured ? html`<small>${t('focus.captured', { n: this.captured })}</small>` : nothing}
      </section>`;
  }
}
customElements.define('gtd-focus', Focus);
