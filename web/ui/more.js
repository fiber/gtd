// The smaller screens: areas, search, settings.
import { store } from './store.js';
import { t, loadLanguage, fmtDay, fmtAgo } from './i18n.js';
import './day.js';
import './contacts.js';
import { View, html, nothing, row, select, chips, meta, shown, veiled, toast, privacy } from './widgets.js';
import { whoChips, editButton, whenOf } from './appoint.js';

class Areas extends View {
  static keep = ['space'];
  static properties = { list: { state: true }, space: { state: true }, brought: { state: true } };
  constructor() {
    super();
    this.space = store.me.user.id;
  }
  async reload() {
    this.list = await this.run(() => store.areas());
  }
  // An area carried over from another server, as the file that server made.
  async carryIn(e) {
    const file = e.target.files[0];
    e.target.value = '';
    if (!file) return;
    const res = await this.run(() => store.carryIn(file));
    if (!res) return;
    this.brought = res;
    await this.reload();
  }

  async add(e) {
    e.preventDefault();
    const input = e.target.querySelector('input');
    if (!input.value.trim()) return;
    await this.run(async () => {
      await store.create(this.space, { kind: 'area', title: input.value.trim(), ...(this.parent ? { parent: this.parent } : {}) });
      input.value = '';
    });
  }
  render() {
    if (!this.list) return nothing;
    return html`
      <header class="bar"><h1>${t('nav.areas')}</h1></header>
      <form class="inline" @submit=${(e) => this.add(e)}>
        <input type="text" placeholder=${t('areas.new')}>
        ${store.me.spaces.filter((s) => !s.docs).length > 1 ? select(store.me.spaces.filter((s) => !s.docs).map((s) => ({ id: s.id, title: s.name })), this.space, (v) => { this.space = v; this.parent = ''; this.requestUpdate(); }) : nothing}
        ${this.list.some((a) => a.space === this.space && a.state === 'active') ? select(this.list.filter((a) => a.space === this.space && a.state === 'active').map((a) => ({ id: a.id, title: '\u00a0\u00a0'.repeat(a.depth) + a.title })),
          this.parent || '', (v) => { this.parent = v; this.requestUpdate(); }, t('areas.top')) : nothing}
        <button>${t('action.add')}</button>
      </form>
      ${this.list.map((a) => html`
        <div class="row ${a.state === 'retired' ? 'finished' : ''}" tabindex="0" style=${'margin-left:' + a.depth * 22 + 'px'}>
          <a class="row-main" href=${'i/' + a.id}>
            <span class="title">${a.title}</span>
            <span class="meta">
              <span class="chip">${t('areas.projects', { n: a.projects })}</span>
              <span class="chip">${t('areas.actions', { n: a.actions })}</span>
              ${a.state === 'active' && !a.projects ? html`<span class="chip stuck">${t('areas.no_projects')}</span>` : nothing}
              ${a.state === 'retired' ? html`<span class="chip">${t('state.retired')}</span>` : nothing}
            </span>
          </a>
          <span class="row-actions">
            <button @click=${() => this.run(() => store.transition(a, a.state === 'active' ? 'retired' : 'active'))}>
              ${t(a.state === 'active' ? 'transition.retired' : 'transition.active')}</button>
          </span>
        </div>`)}
      ${this.list.length ? nothing : html`<p class="empty">${t('areas.empty')}</p>`}
      <details class="carry">
        <summary>${t('carry.in_title')}</summary>
        <p><small>${t('carry.in_about')}</small></p>
        <label class="button">${t('carry.in_pick')}<input type="file" accept=".zip,application/zip" hidden @change=${(e) => this.carryIn(e)}></label>
        ${this.brought ? html`<p class="notice">${t('carry.in_done', { title: this.brought.title, n: Object.values(this.brought.items).reduce((a, b) => a + b, 0), files: this.brought.files })}<br>
          ${t('carry.in_receipt')} <code class="token">${this.brought.receipt}</code></p>` : nothing}
      </details>`;
  }
}
customElements.define('gtd-areas', Areas);

const KINDS = [{ value: '', label: 'search.kind.all' }, { value: 'note', label: 'search.kind.note' }, { value: 'action', label: 'search.kind.action' }, { value: 'project', label: 'search.kind.project' }];

// Search: one list of what has the words typed and what is close to them in
// meaning. The words answer at once; the blended list follows when the
// server has the query's vector. The ranking, the snippets and the filters
// are the server's.
class Search extends View {
  // Back from a hit finds the list as it was: what was typed, the filters,
  // the hits and (the app's job) where it was scrolled to.
  static keep = ['q', 'kind', 'space', 'source', 'similar', 'sort', 'res'];
  static properties = {
    res: { state: true }, hide: { state: true }, kind: { state: true }, space: { state: true }, source: { state: true }, similar: { state: true }, sort: { state: true },
    looking: { state: true }, asking: { state: true }, editing: { state: true },
  };
  constructor() {
    super();
    this.q = this.kind = this.space = this.source = this.similar = this.sort = '';
    this._n = 0;
    // Whether archived notes are left out: kept on this device. What was
    // typed last is kept for this tab.
    try { this.hide = localStorage.getItem('gtd.search.hide') === '1'; } catch { this.hide = false; }
    try { this.q = sessionStorage.getItem('gtd.search.q') || ''; } catch { /* private browsing */ }
  }
  firstUpdated() {
    const input = this.querySelector('input[type=search]');
    input.value = this.q;
    if (!this.res) input.focus();
  }
  // Something changed, or the screen was opened: the full list, in place.
  reload() { this.fetch(0, false); }
  type(q) {
    this.q = q.trim();
    this.similar = '';
    try { sessionStorage.setItem('gtd.search.q', this.q); } catch { /* private browsing */ }
    this.fetch(180, true);
  }
  // fetch asks the server: with quick, first for the hits by words, which
  // need no model, then for the blended list. An answer that comes after
  // the next question was asked is dropped.
  fetch(wait, quick) {
    clearTimeout(this._wait);
    const n = ++this._n;
    this.looking = false;
    if (!this.q && !this.similar) { this.res = null; return; }
    this._wait = setTimeout(async () => {
      const opts = { archived: this.hide ? '0' : '', kind: this.kind, space: this.space, source: this.source, sort: this.sort, group: '1' };
      if (this.similar) {
        const res = await this.run(() => store.search('', { ...opts, similar: this.similar }));
        if (res && n === this._n) this.res = res;
        return;
      }
      if (quick) {
        const first = await this.run(() => store.search(this.q, { ...opts, phase: 'words' }));
        if (!first || n !== this._n) return;
        this.res = first;
        if (first.semantic !== 'pending') return;
      }
      this.looking = true;
      const full = await this.run(() => store.search(this.q, opts));
      if (n !== this._n) return;
      this.looking = false;
      if (full) this.res = full;
    }, wait);
  }
  setFilter(key, value) {
    this[key] = value;
    this.fetch(0, false);
    window.scrollTo(0, 0);
  }
  setHide(on) {
    this.hide = on;
    try { localStorage.setItem('gtd.search.hide', on ? '1' : '0'); } catch { /* private browsing */ }
    this.fetch(0, false);
  }
  // With the PIN the search also looks into confidential notes, for the
  // minutes they stay open.
  async unlockSearch(e) {
    e.preventDefault();
    const input = e.target.querySelector('input[name=note-code]');
    if (await this.run(() => store.unlockNotes(input.value))) this.fetch(0, false);
    else input.value = '';
  }
  // A note can be put away from the list, without opening it.
  async archive(h) {
    await this.run(() => store.transition(h, 'archived'));
    this.fetch(0, false);
  }
  // All notes that have the words can be put away at once; Undo brings them back.
  async archiveAll(notes) {
    this.asking = false;
    const done = [];
    for (const h of notes) {
      if (await this.run(() => store.transition(h, 'archived'))) done.push(h);
    }
    const undo = async () => {
      for (const h of done) {
        const now = await store.item(h.id);
        await store.transition(now, h.state);
      }
      this.fetch(0, false);
    };
    toast(t('search.archived_all', { n: done.length }), false, { label: t('action.undo'), run: undo });
    this.fetch(0, false);
  }
  // Keys in the box: down goes into the list, Esc empties the box.
  boxKey(e) {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      this.querySelector('.hit')?.focus();
    } else if (e.key === 'Escape' && (e.target.value || this.similar)) {
      e.stopPropagation();
      e.target.value = '';
      this.type('');
    }
  }
  // Keys in the list: arrows move (j and k are the app's), up from the
  // first hit goes back to the box, Esc empties the search.
  listKey(e) {
    const rows = [...this.querySelectorAll('.hit')];
    const at = rows.indexOf(document.activeElement);
    const input = this.querySelector('input[type=search]');
    if (at < 0) return;
    if (e.key === 'ArrowDown') rows[Math.min(at + 1, rows.length - 1)].focus();
    else if (e.key === 'ArrowUp') (at ? rows[at - 1] : input).focus();
    else if (e.key === 'Escape') { input.value = ''; this.type(''); input.focus(); } else return;
    e.preventDefault();
  }
  hit(h) {
    const can = h.kind === 'note' && (h.state === 'unsorted' || h.state === 'filed');
    const several = store.me.spaces.length > 1;
    return html`
      <div class="row hit kind-${h.kind}" data-id=${h.id} tabindex="0">
        <span class="mark" data-kind=${h.kind} data-state=${h.state}></span>
        <a class="row-main" href=${'i/' + h.id + (h.at === undefined ? '' : '?at=' + h.at)}>
          <span class="title">${shown(h)}</span>
          ${h.snippet && !veiled(h) ? html`<span class="snippet">${h.snippet.map((x) => (x.m ? html`<mark>${x.t}</mark>` : x.t))}</span>` : nothing}
          <span class="meta">
            <span class="chip kind">${t('kind.' + h.kind)}</span>${meta(h, { state: true, area: true })}
            ${several ? html`<span class="chip">${h.space_name}</span>` : nothing}
            ${h.similar ? html`<span class="chip how meaning" title=${t('search.score_hint')}>≈ ${t('search.by_meaning')} ${Math.round(h.score * 100)}%</span>`
              : h.match === 'title' ? html`<span class="chip how">${t('search.in_title')}</span>`
              : h.match === 'text' ? html`<span class="chip how">${t('search.in_text')}</span>` : nothing}
            <span class="when">${h.kind === 'note' ? t('search.written', { date: fmtDay(h.created) }) : fmtAgo(h.updated)}${
              h.kind === 'note' && new Date(h.updated) - new Date(h.created) > 864e5 ? ' · ' + t('search.changed', { date: fmtDay(h.updated) }) : ''}</span>
          </span>
        </a>
        <span class="row-actions">
          <button class="small" title=${t('search.similar_hint')} @click=${() => this.setFilter('similar', h.id)}>≈ ${t('notes.similar')}</button>
          ${can ? html`<button class="small" @click=${() => this.archive(h)}>${t('transition.archived')}</button>` : nothing}
        </span>
      </div>`;
  }
  render() {
    const r = this.res;
    const hits = r?.hits || [];
    const open = r?.similar_to ? [] : r?.open || [];
    const spaces = store.me.spaces;
    const note = r && ['off', 'offline', 'building'].includes(r.semantic) ? r.semantic : '';
    // The kinds to choose from, each with how many have the words.
    const counts = r && !r.similar_to ? r.counts || {} : null;
    const all = counts ? Object.values(counts).reduce((a, b) => a + b, 0) : 0;
    const kinds = KINDS.map((k) => ({ value: k.value, text: t(k.label) + (counts ? ' ' + (k.value ? counts[k.value] || 0 : all) : '') }));
    // In groups by kind: a heading where the kind changes.
    const GROUP = { project: 'search.kind.project', action: 'search.kind.action', note: 'search.kind.note' };
    const group = (h) => GROUP[h.kind] || 'search.kind.other';
    const heading = (h, i) => (r.grouped && (i === 0 || group(hits[i - 1]) !== group(h))
      ? html`<h2 class="hit-group">${t(group(h))} <span class="n">${hits.filter((x) => group(x) === group(h)).length}${r.total > hits.length ? '+' : ''}</span></h2>` : nothing);
    return html`
      <header class="bar"><h1>${t('nav.search')}</h1></header>
      <input class="search" type="search" placeholder=${t('search.placeholder')} @input=${(e) => this.type(e.target.value)} @keydown=${(e) => this.boxKey(e)}>
      <div class="search-filters">
        ${chips(kinds, this.kind, (v) => this.setFilter('kind', v))}
        ${spaces.length > 1 ? chips([{ value: '', label: 'search.all_spaces' }, ...spaces.map((sp) => ({ value: sp.id, text: sp.name }))], this.space, (v) => this.setFilter('space', v)) : nothing}
        ${r?.sources?.length ? select(r.sources.map((x) => ({ id: x, title: x })), this.source, (v) => this.setFilter('source', v), t('docs.all_sources')) : nothing}
        ${select([{ id: '', title: t('search.sort_best') }, { id: 'new', title: t('search.sort_new') }], this.sort, (v) => this.setFilter('sort', v))}
        <label class="check"><input type="checkbox" .checked=${this.hide} @change=${(e) => this.setHide(e.target.checked)}> ${t('search.hide_archived')}</label>
      </div>
      ${r && !r.similar_to && (r.by_words || r.by_meaning) ? html`<p class="search-options found">
        ${t('search.found_words', { n: r.by_words })}${r.by_meaning ? ' · ' + t('search.found_meaning', { n: r.by_meaning }) : ''}${
          this.looking || note ? '' : r.semantic === 'ok' && !r.by_meaning ? ' · ' + t('search.found_no_meaning') : ''}</p>` : nothing}
      ${r?.similar_to ? html`<p class="notice similar-to">
        <span>${t('search.similar_to', { title: r.similar_to.title })}</span>
        <button @click=${() => this.setFilter('similar', '')}>${t('search.similar_clear')}</button></p>` : nothing}
      ${note ? html`<p class="notice">${t('ai.note.' + note)}</p>` : nothing}
      ${open.length > 1 ? html`<p class="search-options">${this.asking
        ? html`<span>${t('search.archive_all_sure', { n: open.length })}</span>
          <button class="primary" @click=${() => this.archiveAll(open)}>${t('transition.archived')}</button>
          <button @click=${() => { this.asking = false; }}>${t('action.cancel')}</button>`
        : html`<button @click=${() => { this.asking = true; }}>${t('search.archive_all', { n: open.length })}</button>`}</p>` : nothing}
      ${r?.locked ? html`<form class="search-options unlock-search" @submit=${(e) => this.unlockSearch(e)}>
        <span>${t('search.locked')}</span>
        <input class="pin" type="text" name="note-code" inputmode="numeric" pattern="[0-9]*" autocomplete="off" autocorrect="off" spellcheck="false"
          data-lpignore="true" data-1p-ignore data-bwignore data-form-type="other" minlength="4" maxlength="8" required placeholder=${t('note.pin')}>
        <button type="submit">${t('note.unlock')}</button></form>` : nothing}
      ${r?.people?.length ? html`<h2>${t('search.people')}</h2>
        <div class="chips found-people">${r.people.map((p) => html`
          <a class="chip link" href=${'people/' + encodeURIComponent(p.name)}>${p.name}${p.org && p.org !== p.name ? html` <small>${p.org}</small>` : nothing}</a>`)}</div>` : nothing}
      ${r?.events?.length && !privacy.on ? html`<h2>${t('search.events')}</h2>
        <ul class="found-events">${r.events.map((e) => html`
          <li class=${new Date(e.end) < Date.now() ? 'past' : ''}><span class="when">${whenOf(e)}</span>
            <span class="what"><span class="title">${e.title || t('day.untitled')}</span>
              ${e.location ? html`<span class="place">${e.location}</span>` : nothing}${whoChips(e)}</span>
            <span class="tail"><span class="chip calendar">${e.calendar}</span>${editButton(e, (x) => { this.editing = x; })}</span></li>`)}</ul>` : nothing}
      ${this.editing ? html`<gtd-appointment .event=${this.editing} @close=${() => { this.editing = null; this.fetch(0, false); }}></gtd-appointment>` : nothing}
      ${(r?.people?.length || r?.events?.length) && hits.length ? html`<h2>${t('search.items')}</h2>` : nothing}
      <div class="hits" @keydown=${(e) => this.listKey(e)}>${hits.map((h, i) => html`${heading(h, i)}${this.hit(h)}`)}</div>
      ${this.looking ? html`<p class="search-options looking">${t('search.looking')}</p>` : nothing}
      ${r && r.total > hits.length ? html`<p class="search-options">${t('search.cut', { n: hits.length, total: r.total })}</p>` : nothing}
      ${r && !this.looking && !hits.length && !r.people?.length && !r.events?.length ? html`<p class="empty">${t('search.empty')}</p>` : nothing}`;
  }
}
customElements.define('gtd-search', Search);

class Settings extends View {
  static properties = { space: { state: true }, yaml: { state: true }, error: { state: true }, ai: { state: true }, links: { state: true }, linkError: { state: true }, newToken: { state: true }, tokens: { state: true }, madeToken: { state: true }, areas: { state: true }, tokenScope: { state: true }, docs: { state: true } };
  constructor() {
    super();
    this.space = store.me.user.id;
  }
  async reload() {
    const res = await this.run(() => store.templates(this.space));
    if (res) this.yaml = res.yaml;
    this.ai = await this.run(() => store.aiStatus());
    this.links = await this.run(() => store.links());
    this.areas = await this.run(() => store.areas());
    this.tokens = await this.run(() => store.tokens());
    this.docs = (await this.run(() => store.docs()))?.sources || [];
  }
  async removeDocs(name) {
    await this.run(() => store.removeDocs(name));
    this.docs = (await this.run(() => store.docs()))?.sources || [];
  }
  async setLang(lang) {
    await this.run(async () => {
      await store.setMe({ lang });
      await loadLanguage(lang);
      window.dispatchEvent(new PopStateEvent('popstate')); // redraw everything in the new language
      document.querySelector('gtd-app').requestUpdate();
      this.requestUpdate();
    });
  }
  async setContexts(e) {
    const list = e.target.value.split(',').map((s) => s.trim()).filter(Boolean);
    await this.run(async () => {
      await store.setMe({ personal_contexts: list });
      toast(t('settings.saved'));
    });
    this.requestUpdate();
  }
  async setSpaceContexts(sp, e) {
    const list = e.target.value.split(',').map((s) => s.trim()).filter(Boolean);
    await this.run(async () => {
      sp.contexts = (await store.setSpaceContexts(sp.id, list)).contexts;
      toast(t('settings.saved'));
    });
    this.requestUpdate();
  }
  // A space's protected terms and the tier a mention raises an item to.
  async setTerms(sp, text, tier) {
    const list = text.split(',').map((x) => x.trim()).filter(Boolean);
    await this.run(async () => {
      const res = await store.setTerms(sp.id, list, tier);
      sp.terms = res.terms;
      sp.terms_tier = res.tier;
      toast(t('settings.saved'));
    });
    this.requestUpdate();
  }
  async addToken(e) {
    e.preventDefault();
    const f = e.target;
    this.madeToken = await this.run(() => store.addToken(f.label.value, f.scope.value, f.local.checked, f.scope.value === 'mcp' ? f.area.value : ''));
    f.reset();
    this.tokenScope = '';
    this.tokens = await this.run(() => store.tokens());
  }
  async removeToken(id) {
    await this.run(() => store.removeToken(id));
    this.tokens = await this.run(() => store.tokens());
  }
  // A linked server: without an address the other side connects to us and we
  // show the token to enter there; with one, this server connects.
  async addLink(e) {
    e.preventDefault();
    const f = e.target;
    this.linkError = this.newToken = null;
    try {
      const res = await store.addLink({ name: f.name.value, ssh: f.ssh.value, target: f.target.value, token: f.token.value });
      this.links = res;
      this.newToken = res.links.find((l) => l.token);
      f.reset();
    } catch (err) {
      this.linkError = t(err.message);
    }
  }
  async removeLink(name) {
    this.links = await this.run(() => store.removeLink(name));
  }
  async saveTemplates() {
    this.error = '';
    try {
      const res = await store.saveTemplates(this.space, this.querySelector('textarea').value);
      this.yaml = res.yaml;
      toast(t('settings.saved'));
    } catch (e) {
      this.error = e.message;
    }
  }
  // The PIN that opens confidential notes. Setting it asks for the password.
  setPIN(e) {
    e.preventDefault();
    const f = e.target;
    this.run(async () => {
      await store.setPIN(f.password.value, f.pin.value);
      f.reset();
      toast(t('settings.pin_saved'));
      this.requestUpdate();
    });
  }

  async changePassword(e) {
    e.preventDefault();
    const f = e.target;
    this.pwError = null;
    if (f.password.value !== f.repeat.value) {
      this.pwError = { field: 'repeat', key: 'password.mismatch' };
    } else {
      try {
        await store.changePassword(f.current.value, f.password.value);
        f.reset();
        toast(t('settings.password_changed'));
      } catch (err) {
        this.pwError = { field: err.field || 'current', key: err.message };
      }
    }
    this.requestUpdate();
  }
  saveOwnAI(e) {
    e.preventDefault();
    const f = e.target;
    this.run(async () => {
      await store.setOwnAI({ provider: f.provider.value, api_key: f.api_key.value, model: f.model.value.trim() });
      f.api_key.value = '';
      toast(t('settings.saved'));
      this.requestUpdate();
    });
  }

  saveOwnSpeech(e) {
    e.preventDefault();
    const f = e.target;
    this.run(async () => {
      await store.setOwnSpeech({ provider: f.provider.value, api_key: f.api_key.value, model: f.model.value.trim() });
      f.api_key.value = '';
      toast(t('settings.saved'));
      this.requestUpdate();
    });
  }

  // The page is a list of groups that open and close; which ones are open
  // is remembered on this device. A link to a group (#set-links) opens it.
  isOpen(key) {
    if (this.opened === undefined) {
      try { this.opened = JSON.parse(localStorage.getItem('gtd.settings.open') || 'null'); } catch { this.opened = null; }
      this.opened = Array.isArray(this.opened) ? this.opened : ['account'];
      const at = location.hash.replace(/^#set-/, '');
      if (at && at !== location.hash && !this.opened.includes(at)) this.opened.push(at);
    }
    return this.opened.includes(key);
  }

  toggled(key, e) {
    if (e.target.id !== 'set-' + key || e.target.open === this.isOpen(key)) return;
    this.opened = e.target.open ? [...this.opened, key] : this.opened.filter((k) => k !== key);
    try { localStorage.setItem('gtd.settings.open', JSON.stringify(this.opened)); } catch { /* not remembered */ }
  }

  render() {
    const me = store.me;
    return html`
      <header class="bar"><h1>${t('nav.settings')}</h1>
        ${me.user.admin ? html`<a class="button" href="admin">${t('nav.admin')}</a>` : nothing}</header>
      <section class="settings">
        <details class="group" id="set-account" ?open=${this.isOpen('account')} @toggle=${(e) => this.toggled('account', e)}>
          <summary>${t('settings.g_account')}</summary>
        <p>${t('settings.signed_in', { name: me.user.name, server: me.server })}
          <button @click=${() => this.run(async () => { const out = store.me.sso?.logout; await store.logout(); if (out) location.href = out; })}>${t('settings.logout')}</button></p>
        ${me.sso?.on ? html`<p><small>${t(me.sso.password ? 'settings.sso_with_password' : 'settings.sso')}</small></p>` : nothing}
        <form class="password" @submit=${(e) => this.changePassword(e)}>
          <div class="field ${this.pwError?.field === 'current' ? 'invalid' : ''}"><label>${t('settings.password_current')}</label>
            <input type="password" name="current" autocomplete="current-password" required></div>
          <div class="field ${this.pwError?.field === 'password' ? 'invalid' : ''}"><label>${t('settings.password_new')}</label>
            <input type="password" name="password" autocomplete="new-password" minlength="8" maxlength="72" required></div>
          <div class="field ${this.pwError?.field === 'repeat' ? 'invalid' : ''}"><label>${t('settings.password_repeat')}</label>
            <input type="password" name="repeat" autocomplete="new-password" required></div>
          ${this.pwError ? html`<p class="error">${t(this.pwError.key)}</p>` : nothing}
          <button type="submit">${t('settings.password_change')}</button>
        </form>
        <form class="password" @submit=${(e) => this.setPIN(e)}>
          <div class="field"><label>${t('settings.pin')}</label>
            <input class="pin" type="text" name="pin" inputmode="numeric" autocomplete="off" autocorrect="off" spellcheck="false"
              data-lpignore="true" data-1p-ignore data-bwignore data-form-type="other" minlength="4" maxlength="8" pattern="[0-9]{4,8}" required
              placeholder=${t(store.me.pin ? 'settings.pin_set' : 'settings.pin_new')}>
            <small>${t('settings.pin_hint')}</small></div>
          <div class="field"><label>${t('settings.password_current')}</label>
            <input type="password" name="password" autocomplete="current-password" required></div>
          <button type="submit">${t(store.me.pin ? 'settings.pin_change' : 'settings.pin_save')}</button>
        </form>
        </details>
        <details class="group" id="set-prefs" ?open=${this.isOpen('prefs')} @toggle=${(e) => this.toggled('prefs', e)}>
          <summary>${t('settings.g_prefs')}</summary>
        <div class="field"><label>${t('settings.language')}</label>
          ${select([{ id: 'en', title: 'English' }, { id: 'de', title: 'Deutsch' }], me.lang, (v) => this.setLang(v))}</div>
        <div class="field"><label>${t('settings.review_weekday')}</label>
          ${select([1, 2, 3, 4, 5, 6, 7].map((d) => ({ id: String(d), title: new Intl.DateTimeFormat(me.lang, { weekday: 'long' }).format(new Date(2024, 0, d)) })),
            String(me.review.weekday || ''), async (v) => { await this.run(() => store.setMe({ review_weekday: Number(v) })); this.requestUpdate(); document.querySelector('gtd-app').requestUpdate(); },
            t('option.none'))}
          <small>${t('settings.review_hint')}</small></div>
        <div class="field"><label>${t('settings.coach')}</label>
          <div class="tick"><label class="check"><input type="checkbox" .checked=${!!me.user.coach}
            @change=${async (e) => { await this.run(() => store.setMe({ coach: e.target.checked })); this.requestUpdate(); }}>
            <span>${t('settings.coach_on')}</span></label></div>
          <small>${t('settings.coach_hint')}</small></div>
        <div class="field"><label>${t('settings.contexts')}</label>
          <input type="text" .value=${me.user.personal_contexts.join(', ')} @change=${(e) => this.setContexts(e)}>
          <small>${t('settings.contexts_hint')}</small></div>
        <div class="field"><label>${t('settings.aliases')}</label>
          <input type="text" .value=${(me.user.aliases || []).join(', ')} @change=${async (e) => {
            const list = e.target.value.split(',').map((x) => x.trim()).filter(Boolean);
            await this.run(async () => { await store.setMe({ aliases: list }); toast(t('settings.saved')); });
          }}>
          <small>${t('settings.aliases_hint')}</small></div>
        ${me.spaces.filter((sp) => sp.kind === 'shared' && !sp.docs).map((sp) => html`
          <div class="field"><label>${t('settings.space_contexts', { name: sp.name })}</label>
            <input type="text" .value=${(sp.contexts || []).join(', ')} @change=${(e) => this.setSpaceContexts(sp, e)}>
            <small>${t('settings.space_contexts_hint')}</small></div>`)}
        ${me.spaces.filter((sp) => !sp.docs).map((sp) => html`
          <div class="field"><label>${t('settings.people', { name: sp.id === me.user.id ? t('clarify.opt.personal') : sp.name })}</label>
            <input type="text" .value=${(sp.people || []).join(', ')} @change=${async (e) => {
              const list = e.target.value.split(',').map((x) => x.trim()).filter(Boolean);
              await this.run(async () => { sp.people = (await store.setPeople(sp.id, list)).people; toast(t('settings.saved')); });
              this.requestUpdate();
            }}>
            <small>${t('settings.people_hint')}</small></div>`)}
        </details>
        <details class="group" id="set-device" ?open=${this.isOpen('device')} @toggle=${(e) => this.toggled('device', e)}>
          <summary>${t('settings.g_device')}</summary>
        <div class="field"><label>${t('nav.theme')}</label>
          ${select([{ id: 'light', title: t('theme.light') }, { id: 'dark', title: t('theme.dark') }, { id: 'system', title: t('theme.system') }],
            window.gtdTheme(), (v) => { window.gtdTheme(v); document.querySelector('gtd-app').theme = v; })}</div>
        <gtd-offline></gtd-offline>
        <gtd-push></gtd-push>
        <p class="hint">${t('settings.version', { v: store.me.version || '' })}</p>
        </details>
        <details class="group" id="set-ai" ?open=${this.isOpen('ai')} @toggle=${(e) => this.toggled('ai', e)}>
          <summary>${t('settings.g_ai')}</summary>
        <h3>${t('settings.ai')}</h3>
        <p><small>${me.ai?.on ? t(me.ai.own ? 'settings.ai_about_own' : 'settings.ai_about', { model: me.ai.name }) : t('settings.ai_none')}</small></p>
        <form class="password" @submit=${(e) => this.saveOwnAI(e)}>
          <div class="field"><label>${t('settings.ai_own')}</label>
            <select name="provider">${[['anthropic', 'Anthropic (Claude)'], ['gemini', 'Google (Gemini)']].map(([p, name]) => html`<option value=${p} ?selected=${me.ai?.provider === p}>${name}</option>`)}</select>
            <small>${t('settings.ai_own_hint')}</small></div>
          <div class="field"><label>${t('settings.ai_key')}</label>
            <input type="password" name="api_key" autocomplete="off" maxlength="500" ?required=${!me.ai?.own}
              placeholder=${me.ai?.own ? t('settings.ai_key_set') : ''}></div>
          <div class="field"><label>${t('settings.ai_model')}</label>
            <input type="text" name="model" maxlength="100" autocapitalize="off" .value=${me.ai?.model || ''} placeholder=${t('settings.ai_model_default')}></div>
          <div class="buttons"><button type="submit">${t('action.save')}</button>
            ${me.ai?.own ? html`<button type="button" @click=${() => this.run(async () => { await store.removeOwnAI(); toast(t('settings.ai_removed')); this.requestUpdate(); })}>${t('settings.ai_remove')}</button>` : nothing}</div>
        </form>
        <h3>${t('settings.speech')}</h3>
        <p><small>${me.speech?.on ? t(me.speech.own ? 'settings.speech_about_own' : 'settings.speech_about', { model: me.speech.name }) : t('settings.speech_none')}</small></p>
        <form class="password" @submit=${(e) => this.saveOwnSpeech(e)}>
          <div class="field"><label>${t('settings.speech_own')}</label>
            <select name="provider">${[['openai', 'OpenAI'], ['groq', 'Groq']].map(([p, name]) => html`<option value=${p} ?selected=${me.speech?.provider === p}>${name}</option>`)}</select>
            <small>${t('settings.speech_own_hint')}</small></div>
          <div class="field"><label>${t('settings.ai_key')}</label>
            <input type="password" name="api_key" autocomplete="off" maxlength="500" ?required=${!me.speech?.own}
              placeholder=${me.speech?.own ? t('settings.ai_key_set') : ''}></div>
          <div class="field"><label>${t('settings.ai_model')}</label>
            <input type="text" name="model" maxlength="100" autocapitalize="off" .value=${me.speech?.model || ''} placeholder=${t('settings.ai_model_default')}></div>
          <div class="buttons"><button type="submit">${t('action.save')}</button>
            ${me.speech?.own ? html`<button type="button" @click=${() => this.run(async () => { await store.removeOwnSpeech(); toast(t('settings.ai_removed')); this.requestUpdate(); })}>${t('settings.ai_remove')}</button>` : nothing}</div>
        </form>
        <h3>${t('restrict.title')}</h3>
        <p><small>${t('restrict.about')}</small></p>
        ${me.spaces.map((sp) => html`
          <div class="field" title=${t('restrict.default_hint')}><label>${t('restrict.default', { name: sp.id === me.user.id ? t('clarify.opt.personal') : sp.name })}</label>
            ${select(['off', 'local', 'any'].map((x) => ({ id: x, title: t('ai.policy.' + x) })), sp.ai || 'local', async (v) => {
              await this.run(async () => { await store.setAIPolicy(sp.id, v); sp.ai = v; toast(t('settings.saved')); });
              this.requestUpdate();
            })}</div>
          <div class="field"><label>${t('restrict.terms', { name: sp.id === me.user.id ? t('clarify.opt.personal') : sp.name })}</label>
            <input type="text" .value=${(sp.terms || []).join(', ')} @change=${(e) => this.setTerms(sp, e.target.value, sp.terms_tier || 'local')}>
            ${select(['local', 'no_ai', 'private'].map((x) => ({ id: x, title: t('restrict.raises', { tier: t('restrict.' + x) }) })), sp.terms_tier || 'local',
              (v) => this.setTerms(sp, (sp.terms || []).join(','), v))}
            <small>${t('restrict.terms_hint')}</small></div>`)}
        ${this.ai ? html`<p class="notice">${t('ai.label')}: ${t('ai.state.' + this.ai.state)}
          ${this.ai.state === 'off' ? '' : ' · ' + t('ai.counts', { vectors: this.ai.vectors, queued: this.ai.queued })}
          ${this.ai.error ? html`<br><small>${this.ai.error}</small>` : nothing}</p>` : nothing}
        </details>
        <details class="group" id="set-calendars" ?open=${this.isOpen('calendars')} @toggle=${(e) => this.toggled('calendars', e)}>
          <summary>${t('calendar.title')}</summary>
        <gtd-calendars></gtd-calendars>
        </details>
        <details class="group" id="set-contacts" ?open=${this.isOpen('contacts')} @toggle=${(e) => this.toggled('contacts', e)}>
          <summary>${t('contacts.title')}</summary>
        <gtd-contacts></gtd-contacts>
        </details>
        <details class="group" id="set-tokens" ?open=${this.isOpen('tokens')} @toggle=${(e) => this.toggled('tokens', e)}>
          <summary>${t('tokens.title')}</summary>
        <p><small>${t('tokens.about')}</small></p>
        ${(this.tokens || []).filter((k) => !k.link).map((k) => html`
          <div class="row"><span class="row-main"><span class="title">${k.label || k.id}</span>
            <span class="meta"><span class="chip">${k.id}</span>
              ${k.scopes.includes('docs') ? html`<span class="chip">${t('tokens.scope_docs_chip')}</span>` : nothing}
              ${k.scopes.includes('signal') ? html`<span class="chip">${t('tokens.scope_signal_chip')}</span>` : nothing}
              ${k.area ? html`<span class="chip context" title=${t('tokens.area_hint')}>${t('tokens.area_chip', { area: k.area_title })}</span>` : nothing}
              ${k.scopes.includes('mcp') ? html`<span class="chip owner">${t('tokens.scope_mcp_chip')}</span>
                <span class="chip">${t(k.local ? 'restrict.runs_local' : 'restrict.runs_cloud')}</span>` : nothing}
              <span class="chip">${k.last_used ? t('tokens.used', { date: fmtDay(k.last_used) }) : t('tokens.never_used')}</span></span></span>
            <span class="row-actions">
              ${k.scopes.includes('mcp') ? html`<button title=${t('restrict.runs_hint')} @click=${async () => {
                await this.run(() => store.setTokenLocal(k.id, !k.local));
                this.tokens = await this.run(() => store.tokens());
              }}>${t(k.local ? 'restrict.make_cloud' : 'restrict.make_local')}</button>` : nothing}
              <button @click=${() => this.removeToken(k.id)}>${t('tokens.revoke')}</button></span></div>`)}
        ${this.madeToken ? html`<p class="notice">${t('tokens.once')}<br><code class="token">${this.madeToken.token}</code></p>` : nothing}
        <form class="password" @submit=${(e) => this.addToken(e)}>
          <div class="field"><label>${t('tokens.label')}</label><input type="text" name="label" required maxlength="40"></div>
          <div class="field"><label>${t('tokens.scope')}</label>
            <select name="scope" @change=${(e) => { this.tokenScope = e.target.value; }}><option value="capture">${t('tokens.scope_capture')}</option><option value="mcp">${t('tokens.scope_mcp')}</option><option value="docs">${t('tokens.scope_docs')}</option><option value="signal">${t('tokens.scope_signal')}</option></select>
            <small>${t('tokens.scope_hint')}</small></div>
          <div class="field" title=${t('restrict.runs_hint')}><label>${t('restrict.runs')}</label>
            <div class="tick"><label class="check"><input type="checkbox" name="local"><span>${t('restrict.runs_local_tick')}</span></label></div></div>
          <div class="field" ?hidden=${this.tokenScope !== 'mcp'}><label>${t('tokens.area')}</label>
            <select name="area"><option value="">${t('tokens.area_all')}</option>
              ${(this.areas || []).filter((x) => x.state !== 'retired' && x.state !== 'trashed').map((x) => html`<option value=${x.id}>${x.title}${store.me.spaces.length > 1 ? ' · ' + x.space_name : ''}</option>`)}</select>
            <small>${t('tokens.area_hint')}</small></div>
          <button type="submit">${t('tokens.add')}</button>
        </form>
        </details>
        <details class="group" id="set-docs" ?open=${this.isOpen('docs')} @toggle=${(e) => this.toggled('docs', e)}>
          <summary>${t('docs.title')}</summary>
        <p><small>${t('docs.about')}</small></p>
        ${(this.docs || []).map((d) => html`
          <div class="row"><span class="row-main"><span class="title">${d.name}</span>
            <span class="meta"><span class="chip">${d.space_name || d.space}</span>
              <span class="chip">${t('docs.notes', { n: d.notes })}</span>
              ${d.gone ? html`<span class="chip">${t('docs.gone', { n: d.gone })}</span>` : nothing}
              <span class="chip">${d.synced ? t('docs.synced', { when: fmtAgo(d.synced) }) : t('docs.never_synced')}</span></span>
            ${d.root ? html`<small class="from">${d.root}${d.remote ? ' · ' + d.remote : ''}</small>` : nothing}
            <code class="token">${d.command}</code></span>
            <span class="row-actions"><button title=${t('docs.remove_hint')} @click=${() => this.removeDocs(d.name)}>${t('docs.remove')}</button></span></div>`)}
        <p><small>${t('docs.token_hint')}</small></p>
        </details>
        <details class="group" id="set-links" ?open=${this.isOpen('links')} @toggle=${(e) => this.toggled('links', e)}>
          <summary>${t('links.title')}</summary>
        <p><small>${t('links.about')}</small></p>
        ${(this.links?.links || []).map((l) => html`
          <div class="row"><span class="row-main"><span class="title">${l.name}</span>
            <span class="meta"><span class="chip">${l.ssh ? t('links.dials', { ssh: l.ssh }) : t('links.waits')}</span>
              ${l.off ? html`<span class="chip waiting">${t('links.paused')}</span>` : nothing}
              ${l.fingerprint ? html`<span class="chip">${l.fingerprint}</span>` : nothing}
              ${l.waiting ? html`<span class="chip waiting">${t('links.waiting', { n: l.waiting })}</span>` : nothing}</span>
            <input class="link-web" type="url" .value=${l.web || ''} placeholder=${t('links.web')} title=${t('links.web_hint')} aria-label=${t('links.web')}
              @change=${async (e) => { const res = await this.run(() => store.setLinkWeb(l.name, e.target.value.trim())); if (res) { this.links = res; await store.loadMe(); document.querySelector('gtd-app').requestUpdate(); } }}></span>
            <span class="row-actions">
              ${l.agent ? html`<span class="chip">${t(l.local ? 'restrict.runs_local' : 'restrict.runs_cloud')}</span>
                <button title=${t('restrict.runs_hint')} @click=${async () => { this.links = await this.run(() => store.setLinkLocal(l.name, !l.local)); }}>${t(l.local ? 'restrict.make_cloud' : 'restrict.make_local')}</button>` : nothing}
              ${l.ssh ? html`<button @click=${async () => { this.links = await this.run(() => store.pauseLink(l.name, !l.off)); }}>${t(l.off ? 'links.resume' : 'links.pause')}</button>` : nothing}
              <button @click=${() => this.removeLink(l.name)}>${t('links.remove')}</button></span></div>`)}
        ${this.newToken ? html`<p class="notice">${t('links.token_once', { name: this.newToken.name })}<br><code class="token">${this.newToken.token}</code></p>` : nothing}
        <form class="password" @submit=${(e) => this.addLink(e)}>
          <div class="field"><label>${t('links.name')}</label><input type="text" name="name" required maxlength="30"></div>
          <div class="field"><label>${t('links.ssh')}</label><input type="text" name="ssh" placeholder="gtd@host" autocapitalize="off">
            <small>${t('links.ssh_hint')}</small></div>
          <div class="field"><label>${t('links.target')}</label><input type="text" name="target" placeholder="127.0.0.1:8640" autocapitalize="off"></div>
          <div class="field"><label>${t('links.token')}</label><input type="text" name="token" autocomplete="off" autocapitalize="off"></div>
          ${this.linkError ? html`<p class="error">${this.linkError}</p>` : nothing}
          <button type="submit">${t('links.add')}</button>
        </form>
        ${this.links?.key ? html`<p><small>${t('links.key')}</small><br><code class="token">${this.links.key}</code></p>` : nothing}
        ${this.links?.box ? html`<p><small>${t('links.box', { print: this.links.box })}</small></p>` : nothing}
        </details>
        <details class="group" id="set-templates" ?open=${this.isOpen('templates')} @toggle=${(e) => this.toggled('templates', e)}>
          <summary>${t('settings.templates')}</summary>
        ${me.spaces.length > 1 ? select(me.spaces.map((s) => ({ id: s.id, title: s.name })), this.space, (v) => { this.space = v; this.reload(); }) : nothing}
        <textarea class="editor yaml" rows="16" spellcheck="false" .value=${this.yaml || ''}></textarea>
        <small>${t('settings.templates_hint')}</small>
        ${this.error ? html`<p class="error">${this.error}</p>` : nothing}
        <div class="buttons"><button class="primary" @click=${() => this.saveTemplates()}>${t('action.save')}</button></div>
        </details>
      </section>`;
  }
}
customElements.define('gtd-settings', Settings);
