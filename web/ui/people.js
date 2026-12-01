// People: the agenda with one person (what to raise, what you wait for,
// what they wait for, what changed since you last talked), a briefing before
// a conversation and the notes after it. And, on an item you wait for, a
// draft of a follow-up. The server computes every list; what a model
// proposes is marked with ✦ and changes nothing until you save.
import { store } from './store.js';
import { t, fmtAgo, fmtDay } from './i18n.js';
import { View, html, nothing, row, back, go, toast, shown } from './widgets.js';
import { contactCard } from './contacts.js';
import { whoChips, whenOf } from './appoint.js';

const personLink = (name) => 'people/' + encodeURIComponent(name);

// Everyone there could be an agenda with.
class People extends View {
  static properties = { list: { state: true } };

  async reload() {
    this.list = await this.run(() => store.people());
  }

  render() {
    const l = this.list;
    return html`
      <header class="bar"><h1>${t('people.title')}</h1></header>
      <p class="hint">${t('people.about')}</p>
      <gtd-contact-find></gtd-contact-find>
      ${!l ? nothing : l.length ? l.map((p) => html`
        <div class="row" data-name=${p.name}>
          <a class="row-main" href=${personLink(p.name)}>
            <span class="title">${p.name}</span>
            <span class="meta">
              ${p.raise ? html`<span class="chip context">${t('people.n_raise', { n: p.raise })}</span>` : nothing}
              ${p.waiting ? html`<span class="chip waiting">${t('people.n_waiting', { n: p.waiting })}</span>` : nothing}
              ${p.owed ? html`<span class="chip due">${t('people.n_owed', { n: p.owed })}</span>` : nothing}
              ${p.talked ? html`<span class="ages">${t('people.talked_ago', { ago: fmtAgo(p.talked) })}</span>` : nothing}
            </span>
          </a>
        </div>`) : html`<p class="empty">${t('people.none')}</p>`}`;
  }
}
customElements.define('gtd-people', People);

// The agenda with one person.
class Person extends View {
  static properties = {
    name: {}, data: { state: true }, brief: { state: true }, asking: { state: true }, settings: { state: true },
    notes: { state: true }, ticked: { state: true }, proposed: { state: true }, lines: { state: true }, saving: { state: true },
  };

  // What was typed and ticked is still there after a look at an item.
  static keep = ['notes', 'ticked', 'proposed', 'lines', 'brief'];

  constructor() {
    super();
    this.notes = '';
    this.ticked = [];
    this.proposed = {};
    this.lines = [];
  }

  willUpdate(changed) {
    if (changed.has('name') && changed.get('name') !== undefined) {
      this.data = this.brief = null;
      this.notes = '';
      this.ticked = [];
      this.proposed = {};
      this.lines = [];
      this.reload();
    }
  }

  async reload() {
    const name = this.name;
    const data = await this.run(() => store.person(name));
    if (data && name === this.name) this.data = data;
  }

  async talked() {
    await this.run(() => store.setTalked(this.name));
    toast(t('people.talked_set'));
    this.reload();
  }

  // AI, on request: a short briefing. It is shown, nothing is stored.
  async briefMe() {
    this.asking = 'brief';
    const res = await this.run(() => store.briefMe(this.name));
    this.asking = '';
    if (!res) return;
    this.brief = res.html ? res : null;
    if (!res.html) toast(t('people.brief_nothing'));
    else if (res.skipped) toast(t('people.skipped', { n: res.skipped }));
  }

  // AI, on request: which items the notes settle, and which task lines they
  // hold. The settled ones are marked, not ticked.
  async suggest() {
    this.asking = 'after';
    const res = await this.run(() => store.afterTalk(this.name, this.notes));
    this.asking = '';
    if (!res) return;
    this.proposed = Object.fromEntries(res.settled.map((x) => [x.id, x.quote]));
    this.lines = res.lines.map((l) => ({ ...l, on: true }));
    const n = res.settled.length + res.lines.length;
    toast(t(n ? 'people.suggested' : 'people.suggested_none', { n }) + (res.skipped ? ' ' + t('people.skipped', { n: res.skipped }) : ''));
  }

  tick(id, on) {
    this.ticked = on ? [...this.ticked, id] : this.ticked.filter((x) => x !== id);
  }

  async save() {
    if (this.saving) return;
    this.saving = true;
    const d = this.data;
    const open = d.settle.filter((id) => this.ticked.includes(id));
    const lines = this.lines.filter((l) => l.on).map((l) => ({ who: l.who, text: l.text }));
    const res = await this.run(() => store.saveTalk(this.name, { notes: this.notes, done: open, lines }));
    this.saving = false;
    if (!res) return;
    this.notes = '';
    this.ticked = [];
    this.proposed = {};
    this.lines = [];
    toast(t('people.saved', { n: res.done }), false, res.note ? { label: t('people.open_note'), run: () => go('/i/' + res.note) } : undefined);
    this.reload();
  }

  list(key, title, items, opts = {}) {
    if (!items.length) return nothing;
    return html`<section class="agenda" data-list=${key}><h2>${title} <span class="n">${items.length}</span></h2>
      ${items.map((b) => row(b, { state: !!opts.state }))}</section>`;
  }

  after(d) {
    const ai = store.me.ai?.on;
    const open = [...d.raise, ...d.waiting].filter((b) => d.settle.includes(b.id));
    const some = this.notes.trim() || this.ticked.length || this.lines.some((l) => l.on);
    return html`
      <section class="agenda after">
        <h2>${t('people.after')}</h2>
        <p class="hint">${t('people.after_hint')}</p>
        <textarea rows="5" placeholder=${t('people.notes_placeholder')} .value=${this.notes} @input=${(e) => { this.notes = e.target.value; }}></textarea>
        ${ai ? html`<div class="buttons"><button ?disabled=${this.asking === 'after' || !this.notes.trim()} title=${t('people.suggest_hint', { model: store.me.ai.name })}
          @click=${() => this.suggest()}>${this.asking === 'after' ? t('tasklines.asking') : '✦ ' + t('people.suggest')}</button></div>` : nothing}
        ${open.length ? html`<div class="settle"><label>${t('people.settled')}</label>
          ${open.map((b) => html`
            <label class="check ${this.proposed[b.id] ? 'has' : ''}"><input type="checkbox" .checked=${this.ticked.includes(b.id)} @change=${(e) => this.tick(b.id, e.target.checked)}>
              <span>${this.proposed[b.id] ? html`<b class="spark">✦</b> ` : nothing}${shown(b)}
                ${this.proposed[b.id] ? html`<small>“${this.proposed[b.id]}”</small>` : nothing}</span></label>`)}</div>` : nothing}
        ${this.lines.length ? html`<div class="settle"><label>${t('tasklines.title')}</label>
          ${this.lines.map((l) => html`
            <label class="check has"><input type="checkbox" .checked=${l.on} @change=${(e) => { l.on = e.target.checked; this.requestUpdate(); }}>
              <span><b class="spark">✦</b> <b>${l.who === 'me' ? t('tasklines.me') : l.who || t('tasklines.open')}:</b> ${l.text}
                <small>“${l.quote}”</small></span></label>`)}</div>` : nothing}
        <div class="buttons"><button class="primary" ?disabled=${this.saving || !some} @click=${() => this.save()}>${t('people.save')}</button></div>
      </section>`;
  }

  // The small calls ahead with this person: occasions to raise something.
  calls(d) {
    if (!(d.calls || []).length) return nothing;
    return html`
      <section class="next-calls"><h2>${t('people.calls')}</h2>
        ${d.calls.map((e) => html`<div class="row"><span class="row-main"><span class="title">${e.title || t('day.untitled')}</span>
          <span class="meta"><span class="ages">${whenOf(e)}</span>${whoChips({ ...e, who: (e.who || []).filter((c) => c.name.toLowerCase() !== d.name.toLowerCase()) })}
            ${e.join ? html`<a class="chip link join" href=${e.join} target="_blank" rel="noopener">${t('day.join')}</a>` : nothing}</span></span></div>`)}
      </section>`;
  }

  async setMails(list) {
    const res = await this.run(() => store.setPersonMails(this.name, list));
    if (res) this.data = { ...this.data, ...res };
  }

  async setContact(name) {
    const res = await this.run(() => store.setPersonContact(this.name, name));
    if (res) this.data = { ...this.data, ...res };
  }

  // How a calendar knows this person: the mail addresses pinned to them, and
  // which of the user's contacts they are.
  known(d) {
    const mails = d.mails || [];
    return html`
      <details class="fields person-known" open>
        <summary @click=${(e) => { e.preventDefault(); this.settings = false; }}>${t('people.known')}</summary>
        <div class="field"><label>${t('people.mails')}</label>
          <div class="chips">${mails.map((m) => html`<span class="chip">${m}
            <button class="x" aria-label=${t('action.remove')} @click=${() => this.setMails(mails.filter((x) => x !== m))}>×</button></span>`)}</div>
          ${(d.offer || []).length ? html`<div class="suggest"><span>${t('people.mails_offer')}</span>
            ${d.offer.map((m) => html`<button type="button" class="chip pick" @click=${() => this.setMails([...mails, m])}>${m}</button>`)}</div>` : nothing}
          <input type="text" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder=${t('people.mails_add')}
            @change=${(e) => { const v = e.target.value.trim(); e.target.value = ''; if (v) this.setMails([...mails, v]); }}>
          <small>${t('people.mails_hint')}</small></div>
        ${d.birthday ? html`<div class="field"><label>${t('people.birthday')}</label>
          <label class="check"><input type="checkbox" .checked=${d.birthday === 'shown'}
            @change=${async (e) => { const res = await this.run(() => store.showBirthday(this.name, e.target.checked)); if (res) this.data = { ...this.data, ...res }; }}>
            <span>${t('people.birthday_show')}</span></label></div>` : nothing}
        ${store.me.contacts ? html`<div class="field"><label>${t('people.is_contact')}</label>
          <gtd-contact-pick .value=${d.is_contact || ''} @pick=${(e) => this.setContact(e.detail)}></gtd-contact-pick>
          <small>${t('people.is_contact_hint')}</small></div>` : nothing}
      </details>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const ai = store.me.ai?.on;
    const any = d.raise.length + d.waiting.length + d.owed.length;
    return html`
      <div class="backline"><button class="back" @click=${() => back('/people')}>‹ ${t('action.back')}</button></div>
      <header class="bar person">
        <h1>${d.name}</h1>
        <span class="buttons">
          ${ai && any ? html`<button ?disabled=${this.asking === 'brief'} title=${t('people.brief_hint', { model: store.me.ai.name })}
            @click=${() => this.briefMe()}>${this.asking === 'brief' ? t('tasklines.asking') : '✦ ' + t('people.brief')}</button>` : nothing}
          <button @click=${() => this.talked()}>${t('people.talked_today')}</button>
          <button class=${this.settings ? 'on' : ''} title=${t('people.settings_hint')} aria-expanded=${this.settings ? 'true' : 'false'}
            @click=${() => { this.settings = !this.settings; }}>${t('nav.settings')}</button>
        </span>
      </header>
      ${this.settings ? this.known(d) : nothing}
      ${contactCard(d.card)}
      ${this.calls(d)}
      <p class="hint">${d.talked ? t('people.last_talked', { day: fmtDay(d.talked), ago: fmtAgo(d.talked) }) : t('people.never_talked')}</p>
      ${this.brief ? html`<div class="notice briefing"><label>✦ ${t('people.briefing')}</label>
        <div class="body" .innerHTML=${this.brief.html}></div>
        <button class="link" @click=${() => { this.brief = null; }}>${t('action.close')}</button></div>` : nothing}
      ${any ? nothing : html`<p class="empty">${t('people.nothing', { name: d.name })}</p>`}
      ${this.list('raise', t('people.raise'), d.raise)}
      ${this.list('waiting', t('people.waiting'), d.waiting)}
      ${this.list('owed', t('people.owed'), d.owed)}
      ${this.list('changed', t('people.changed'), d.changed, { state: true })}
      ${this.after(d)}`;
  }
}
customElements.define('gtd-person', Person);

// A follow-up for something you wait for: drafted on request, to copy.
// gtd sends nothing.
class Nudge extends View {
  static properties = { item: {}, text: { state: true }, asking: { state: true } };

  willUpdate(changed) {
    if (changed.has('item') && changed.get('item')?.id !== this.item?.id) this.text = undefined;
  }

  async draft() {
    this.asking = true;
    const res = await this.run(() => store.nudge(this.item.id));
    this.asking = false;
    if (res) this.text = res.text;
  }

  async copy() {
    const text = this.querySelector('textarea').value;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const el = this.querySelector('textarea'); // no clipboard access: select it, for the user's own copy
      el.focus();
      el.select();
      toast(t('nudge.select'));
      return;
    }
    toast(t('nudge.copied'));
  }

  async toThread() {
    const text = this.querySelector('textarea').value.trim();
    if (!text) return;
    const ok = await this.run(() => store.comment(this.item, text));
    if (ok) this.text = undefined;
  }

  render() {
    if (!this.item?.can_nudge || !store.me.ai?.on) return nothing;
    if (this.text === undefined) {
      return html`<div class="buttons nudge"><button ?disabled=${this.asking} title=${t('nudge.hint', { model: store.me.ai.name })}
        @click=${() => this.draft()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('nudge.draft')}</button></div>`;
    }
    return html`
      <div class="notice nudge"><label>✦ ${t('nudge.title')}</label>
        <textarea rows="4" .value=${this.text}></textarea>
        <div class="buttons">
          <button class="primary" @click=${() => this.copy()}>${t('nudge.copy')}</button>
          <button @click=${() => this.toThread()}>${t('nudge.to_thread')}</button>
          <button class="link" @click=${() => { this.text = undefined; }}>${t('action.close')}</button>
          <small>${t('nudge.not_sent')}</small>
        </div>
      </div>`;
  }
}
customElements.define('gtd-nudge', Nudge);
