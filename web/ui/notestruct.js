// Structure for a pile of notes. On a note's page: the notes near it, the
// links that could be made in its text, and a model's proposal for headings
// (gtd-note-extras). From Notes: the map of what the notes are about
// (gtd-notes-map), the bulk pass over suggested links (gtd-notes-links) and
// the notes with little in them (gtd-notes-thin).
//
// Everything is worked out on the server; this draws it. Nothing is linked,
// rewritten or put away except by the user's own button.
import { store } from './store.js';
import { t, fmtDate } from './i18n.js';
import { View, html, nothing, go, back, toast, veiled, shown } from './widgets.js';
import { svg } from 'lit';

const where = (n) => [n.project_title || n.area_title || t('state.' + n.state), store.me.spaces.length > 1 ? n.space_name : ''].filter(Boolean).join(' · ');
// A hit that names a passage links to it, and shows it.
const passageLink = (n) => 'i/' + n.id + (n.at === undefined ? '' : '?at=' + n.at);
const passageText = (n) => (n.snippet ? html`<span class="excerpt passage">${n.snippet.map((x) => (x.m ? html`<mark>${x.t}</mark>` : x.t))}</span>`
  : n.excerpt ? html`<span class="excerpt">${n.excerpt}</span>` : nothing);
const backline = () => html`<div class="backline"><button class="back" @click=${() => back('/notes')}>‹ ${t('nav.notes')}</button></div>`;

// tickList renders suggested links as a list of tick boxes.
function tickList(list, picked, toggle) {
  return html`<ul class="link-ticks">${list.map((s) => html`<li><label>
    <input type="checkbox" .checked=${picked.has(s.target)} @change=${() => toggle(s.target)}>
    <span class="passage">${s.before}<mark>${s.match}</mark>${s.after}</span>
    <span class="chip link">→ ${s.title}</span>
    ${s.kind === 'unresolved' ? html`<small>${t('suggest.unresolved')}</small>` : nothing}
  </label></li>`)}</ul>`;
}

class NoteExtras extends View {
  static properties = {
    item: {}, links: { state: true }, picked: { state: true }, proposal: { state: true }, reading: { state: true }, summary: { state: true },
    sel: { state: true }, like: { state: true }, finding: { state: true },
  };

  // What is selected in the note's text can be looked for elsewhere.
  connectedCallback() {
    super.connectedCallback();
    this._sel = () => this.selected();
    document.addEventListener('selectionchange', this._sel);
    window.addEventListener('scroll', this._sel, { passive: true });
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener('selectionchange', this._sel);
    window.removeEventListener('scroll', this._sel);
  }
  selected() {
    const sel = document.getSelection();
    const body = this.closest('gtd-note')?.querySelector('.item-body');
    let next = null;
    if (sel && !sel.isCollapsed && sel.rangeCount && body?.contains(sel.anchorNode) && body.contains(sel.focusNode)) {
      const text = sel.toString().trim().slice(0, 2000);
      const box = sel.getRangeAt(0).getBoundingClientRect();
      if (text.length >= 3) next = { text, x: Math.round(Math.min(Math.max(box.left + box.width / 2, 90), window.innerWidth - 90)), y: Math.round(box.bottom + 8) };
    }
    if (next?.text !== this.sel?.text || next?.x !== this.sel?.x || next?.y !== this.sel?.y) this.sel = next;
  }
  async findLike() {
    const text = this.sel?.text;
    if (!text) return;
    this.finding = true;
    const id = this.item.id;
    const res = await this.run(() => store.like(text, id));
    this.finding = false;
    if (res && this.item?.id === id) this.like = { text, ...res };
  }
  async linkLike(h) {
    if (await this.run(() => store.seeAlso(this.item.id, h.id))) {
      h.linked = true;
      toast(t('related.linked', { title: shown(h) }));
      this.requestUpdate();
    }
  }

  willUpdate(changed) {
    if (!changed.has('item') || !this.item) return;
    const key = this.item.id + ':' + this.item.rev;
    if (key === this._key) return;
    if (this._key?.split(':')[0] !== this.item.id) this.proposal = this.like = null;
    this._key = key;
    this.loadLinks();
  }

  async loadLinks() {
    const it = this.item;
    this.links = [];
    if (it.kind !== 'note' || it.locked || it.state === 'trashed') return;
    try {
      const res = await store.noteLinks(it.id);
      if (this.item?.id !== it.id) return;
      this.links = res.suggestions;
      this.picked = new Set(res.suggestions.map((s) => s.target));
    } catch { /* suggestions are an extra: the page works without them */ }
  }

  toggle(target) {
    const p = new Set(this.picked);
    if (!p.delete(target)) p.add(target);
    this.picked = p;
  }

  async link(n) {
    if (await this.run(() => store.seeAlso(this.item.id, n.id))) toast(t('related.linked', { title: shown(n) }));
  }

  async linkPicked() {
    const res = await this.run(() => store.acceptLinks(this.item.id, [...this.picked]));
    if (res) toast(t('suggest.done', { n: res.linked }));
  }

  async propose() {
    this.reading = true;
    this.proposal = null;
    const id = this.item.id;
    const res = await this.run(() => store.proposeStructure(id));
    this.reading = false;
    if (!res || this.item?.id !== id) return;
    this.proposal = res;
    this.summary = !!res.body_summary;
  }

  async useProposal() {
    const p = this.proposal;
    const text = this.summary && p.body_summary ? p.body_summary : p.body;
    if (await this.run(() => store.patch(this.item, { body: text }))) {
      this.proposal = null;
      toast(t('structure.used'));
    }
  }

  related() {
    const it = this.item;
    const list = it.related_notes || [];
    const state = it.related_state;
    if (!list.length && state === 'ok') return nothing;
    return html`<section class="related-notes">
      <h2>${t('related.title')}</h2>
      ${state !== 'ok' ? html`<p class="notice">${t('related.not_ready')} · ${t('ai.state.' + state)}</p>` : nothing}
      ${list.map((n) => html`<div class="rel-note">
        <span class="closeness c${n.close}" title=${t('related.close.' + n.close)} aria-label=${t('related.close.' + n.close)}><i></i><i></i><i></i></span>
        <a class="title" href=${passageLink(n)}>${shown(n)}</a>
        <span class="when">${fmtDate(n.written)} · ${where(n)}</span>
        ${veiled(n) ? nothing : passageText(n)}
        ${it.state === 'trashed' ? nothing : html`<button class="small" title=${t('related.link_hint')} @click=${() => this.link(n)}>${t('related.link')}</button>`}
      </div>`)}
    </section>`;
  }

  // "Find similar": the passages of other notes and items closest to what
  // is selected in this note's text.
  similarTo() {
    const it = this.item;
    const l = this.like;
    const prevent = (e) => e.preventDefault(); // a click must not drop the selection
    return html`<section class="like-passages">
      ${this.sel && !this.finding ? html`<button class="primary find-similar" style=${`left:${this.sel.x}px;top:${this.sel.y}px`}
        @mousedown=${prevent} @click=${() => this.findLike()}>≈ ${t('like.find')}</button>` : nothing}
      <div class="buttons">
        <button ?disabled=${!this.sel || this.finding} title=${t('like.hint')} @mousedown=${prevent} @click=${() => this.findLike()}>≈ ${t(this.finding ? 'like.finding' : 'like.find_selection')}</button>
        ${l ? html`<button class="link" @click=${() => { this.like = null; }}>${t('action.close')}</button>` : nothing}
      </div>
      ${l ? html`
        <h2>${t('like.title')}</h2>
        <blockquote class="like-text">${l.text.length > 160 ? l.text.slice(0, 160) + '…' : l.text}</blockquote>
        ${l.state !== 'ok' ? html`<p class="notice">${t('related.not_ready')} · ${t('ai.state.' + l.state)}</p>` : nothing}
        ${l.hits.map((h) => html`<div class="rel-note">
          <span class="mark" data-kind=${h.kind} data-state=${h.state}></span>
          <a class="title" href=${passageLink(h)}>${shown(h)}</a>
          <span class="when">${fmtDate(h.written)} · ${where(h)}</span>
          ${veiled(h) ? nothing : passageText(h)}
          ${it.state === 'trashed' || it.tracked && !it.tracked.gone ? nothing : h.linked
            ? html`<span class="chip link">${t('like.linked')}</span>`
            : html`<button class="small" title=${t('related.link_hint')} @click=${() => this.linkLike(h)}>${t('related.link')}</button>`}
        </div>`)}
        ${l.state === 'ok' && !l.hits.length ? html`<p class="empty">${t('like.none')}</p>` : nothing}` : nothing}
    </section>`;
  }

  suggested() {
    const list = this.links || [];
    if (!list.length) return nothing;
    return html`<section class="suggested-links">
      <h2>${t('suggest.suggested', { n: list.length })}</h2>
      ${tickList(list, this.picked, (x) => this.toggle(x))}
      <button class="primary" ?disabled=${!this.picked.size} @click=${() => this.linkPicked()}>${t('suggest.link_these', { n: this.picked.size })}</button>
    </section>`;
  }

  structure() {
    const it = this.item;
    if (!store.me.ai?.on || !it.body || it.state === 'trashed') return nothing;
    const p = this.proposal;
    return html`<section class="structure">
      <button ?disabled=${this.reading} title=${t('structure.hint', { model: store.me.ai.name })} @click=${() => this.propose()}>
        ${this.reading ? t('structure.reading') : '✦ ' + t('structure.propose')}</button>
      ${p?.discarded ? html`<p class="notice">${t('structure.discarded.' + p.discarded, { n: p.n })}</p>` : nothing}
      ${p?.unchanged ? html`<p class="notice">${t('structure.unchanged')}</p>` : nothing}
      ${p?.body ? html`
        <div class="structure-preview">
          <div><label>${t('structure.before')}</label><div class="body" .innerHTML=${p.html_before}></div></div>
          <div><label>✦ ${t('structure.after')}</label><div class="body" .innerHTML=${this.summary && p.html_summary ? p.html_summary : p.html_after}></div></div>
        </div>
        <p class="hint">${t('structure.checked')}</p>
        <div class="buttons">
          ${p.body_summary ? html`<label class="check"><input type="checkbox" .checked=${this.summary} @change=${(e) => { this.summary = e.target.checked; }}> ${t('structure.with_summary')}</label>` : nothing}
          <button class="primary" @click=${() => this.useProposal()}>${t('structure.use')}</button>
          <button @click=${() => { this.proposal = null; }}>${t('structure.discard')}</button>
        </div>` : nothing}
    </section>`;
  }

  render() {
    const it = this.item;
    if (!it || it.kind !== 'note' || it.locked) return nothing;
    return html`${this.similarTo()}${this.related()}${this.suggested()}${this.structure()}`;
  }
}
customElements.define('gtd-note-extras', NoteExtras);

// ---- the map ----

// Twelve hues that stay apart; the loose group is grey.
const HUES = [258, 24, 168, 338, 205, 96, 48, 290, 0, 140, 225, 315];
const colour = (g, loose) => (loose ? 'var(--faint)' : `hsl(${HUES[g % HUES.length]} 62% 52%)`);
const W = 1000, H = 620, PAD = 26;

class NotesMap extends View {
  static keep = ['archived', 'group', 'names'];
  static properties = {
    data: { state: true }, archived: { state: true }, group: { state: true }, sel: { state: true }, names: { state: true }, naming: { state: true }, skipped: { state: true },
  };

  constructor() {
    super();
    this.group = -1;
    this.names = {};
  }

  async reload() {
    clearTimeout(this._again);
    const d = await this.run(() => store.notesMap(this.archived));
    if (!d) return;
    this.data = d;
    if (this.group >= d.groups.length) this.group = -1;
    if (d.drawing || d.state === 'building') this._again = setTimeout(() => this.reload(), 1500);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    clearTimeout(this._again);
  }

  label(g, i) {
    return this.names[i] || g.label || t(g.loose ? 'map.loose' : 'map.unnamed', { n: i + 1 });
  }

  pick(g) {
    this.group = this.group === g ? -1 : g;
    this.sel = '';
  }

  dot(e, n) {
    // A mouse has shown the title on the way; a finger has not: the first
    // tap shows it, the second opens the note.
    if (e.pointerType === 'mouse' || this.sel === n.id) go('/i/' + n.id);
    else this.sel = n.id;
  }

  async name() {
    this.naming = true;
    const res = await this.run(() => store.nameGroups(this.archived));
    this.naming = false;
    if (!res) return;
    this.names = res.names;
    this.skipped = res.skipped;
  }

  picture(d) {
    const r = d.notes.length > 800 ? [2.5, 3.5, 5] : d.notes.length > 250 ? [3.5, 5, 7] : [5, 7, 10];
    const at = (n) => [PAD + n.x * (W - 2 * PAD), PAD + n.y * (H - 2 * PAD)];
    const mids = d.groups.map(() => [0, 0, 0]);
    for (const n of d.notes) {
      const [x, y] = at(n);
      const m = mids[n.group];
      m[0] += x; m[1] += y; m[2]++;
    }
    // Where each cluster's name stands: in its middle, moved down where it
    // would lie on another name.
    const names = d.groups.map((g, i) => ({ g, i, x: mids[i][0] / (mids[i][2] || 1), y: mids[i][1] / (mids[i][2] || 1) }))
      .filter((l) => !l.g.loose && mids[l.i][2]).sort((a, b) => a.y - b.y);
    names.forEach((l, k) => {
      l.x = Math.min(Math.max(l.x, 150), W - 150);
      for (const o of names.slice(0, k)) if (Math.abs(o.x - l.x) < 300 && l.y - o.y < 24) l.y = o.y + 24;
    });
    return html`<svg class="map" viewBox="0 0 ${W} ${H}" role="img" aria-label=${t('map.title')}>
      ${d.notes.map((n) => {
        const [x, y] = at(n);
        const g = d.groups[n.group];
        const off = this.group >= 0 && this.group !== n.group;
        return svg`<circle class=${(off ? 'off ' : '') + (this.sel === n.id ? 'sel ' : '') + (n.state === 'archived' ? 'archived' : '')}
          cx=${x.toFixed(1)} cy=${y.toFixed(1)} r=${r[n.size - 1]} fill=${colour(n.group, g.loose)}
          @click=${(e) => this.dot(e, n)} @pointerenter=${(e) => { if (e.pointerType === 'mouse') this.sel = n.id; }}><title>${shown(n)}</title></circle>`;
      })}
      ${names.map((l) => svg`<text class=${this.group >= 0 && this.group !== l.i ? 'off' : ''}
        x=${l.x.toFixed(1)} y=${l.y.toFixed(1)} text-anchor="middle" @click=${() => this.pick(l.i)}>${this.label(l.g, l.i)}</text>`)}
    </svg>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const sel = d.notes.find((n) => n.id === this.sel);
    const ready = d.state === 'ok' && d.notes.length > 0;
    return html`
      ${backline()}
      <h1>${t('map.title')}</h1>
      <div class="filters map-filters">
        <label class="check"><input type="checkbox" .checked=${!!this.archived} @change=${(e) => { this.archived = e.target.checked; this.group = -1; this.reload(); }}> ${t('map.archived')}</label>
        ${ready && store.me.ai?.on ? html`<button ?disabled=${this.naming} title=${t('map.name_hint', { model: store.me.ai.name })} @click=${() => this.name()}>
          ${this.naming ? t('structure.reading') : '✦ ' + t('map.name')}</button>` : nothing}
      </div>
      ${d.state !== 'ok' ? html`<p class="notice">${t('map.not_ready')} · ${t('ai.state.' + d.state)}</p>` : nothing}
      ${d.drawing ? html`<p class="notice">${t('map.drawing')}</p>` : nothing}
      ${d.cut ? html`<p class="notice">${t('map.cut', { n: d.notes.length + d.unread, total: d.total })}</p>` : nothing}
      ${d.unread && d.state === 'ok' ? html`<p class="notice">${t('map.unread', { n: d.unread })}</p>` : nothing}
      ${this.skipped ? html`<p class="notice">${t('map.skipped', { n: this.skipped })}</p>` : nothing}
      ${ready ? html`
        <p class="hint">${t('map.how', { n: d.notes.length })}</p>
        ${this.picture(d)}
        <p class="map-sel">${sel ? html`<a href=${'i/' + sel.id}>${shown(sel)}</a> <span class="chip" style=${'--c:' + colour(sel.group, d.groups[sel.group].loose)}>${this.label(d.groups[sel.group], sel.group)}</span>` : html`<span>${t('map.sel_none')}</span>`}</p>
        <div class="map-legend">${d.groups.map((g, i) => html`
          <button class=${'chip pick' + (this.group === i ? ' on' : '')} style=${'--c:' + colour(i, g.loose)} @click=${() => this.pick(i)}>
            <i class="swatch" style=${'background:' + colour(i, g.loose)}></i>${this.label(g, i)} <span class="n">${g.count}</span></button>`)}</div>
        <div class="map-list">${d.groups.map((g, i) => (this.group >= 0 && this.group !== i ? nothing : html`
          <details ?open=${this.group === i}>
            <summary><i class="swatch" style=${'background:' + colour(i, g.loose)}></i>${this.label(g, i)} <span class="n">${g.count}</span></summary>
            <ul>${d.notes.filter((n) => n.group === i).map((n) => html`<li><a href=${'i/' + n.id}>${shown(n)}</a>
              ${n.state === 'archived' ? html`<span class="chip state s-archived">${t('state.archived')}</span>` : nothing}</li>`)}</ul>
          </details>`))}</div>` : nothing}
      ${d.state === 'ok' && !d.notes.length && !d.drawing ? html`<p class="empty">${t('notes.empty')}</p>` : nothing}`;
  }
}
customElements.define('gtd-notes-map', NotesMap);

// ---- suggested links, note by note ----

class NotesLinks extends View {
  static keep = ['skipped'];
  static properties = { data: { state: true }, skipped: { state: true }, open: { state: true }, links: { state: true }, picked: { state: true } };

  constructor() {
    super();
    this.skipped = [];
    this.open = '';
  }

  async reload() {
    this.data = await this.run(() => store.linksPass());
    const first = this.list()[0];
    if (first && !this.list().some((n) => n.id === this.open)) this.show(first);
  }

  list() {
    return (this.data?.notes || []).filter((n) => !this.skipped.includes(n.id));
  }

  async show(n) {
    this.open = n.id;
    this.links = null;
    const res = await this.run(() => store.noteLinks(n.id));
    if (!res || this.open !== n.id) return;
    this.links = res.suggestions;
    this.picked = new Set(res.suggestions.map((s) => s.target));
  }

  toggle(target) {
    const p = new Set(this.picked);
    if (!p.delete(target)) p.add(target);
    this.picked = p;
  }

  async accept(n, targets) {
    if (!targets) {
      const res = await this.run(() => store.noteLinks(n.id));
      if (!res) return;
      targets = res.suggestions.map((s) => s.target);
    }
    const res = await this.run(() => store.acceptLinks(n.id, targets));
    if (res) toast(t('suggest.done', { n: res.linked }));
  }

  skip(n) {
    this.skipped = [...this.skipped, n.id];
    this.open = '';
    const next = this.list()[0];
    if (next) this.show(next);
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const list = this.list();
    return html`
      ${backline()}
      <h1>${t('suggest.title')}</h1>
      <p class="hint">${t('suggest.how')}</p>
      ${list.length ? html`<p class="notice">${t('suggest.count', { n: d.total, notes: d.notes.length })}${d.more ? ' ' + t('suggest.more', { n: d.more }) : ''}</p>` : html`<p class="empty">${t('suggest.none')}</p>`}
      ${list.map((n) => html`<div class=${'pass-note' + (this.open === n.id ? ' open' : '')}>
        <div class="pass-head">
          <a class="title" href=${'i/' + n.id}>${shown(n)}</a>
          <span class="chip link">${t('suggest.n', { n: n.count })}</span>
          <span class="when">${where(n)}</span>
          ${n.read_only ? html`<small>${t('suggest.at_source')}</small>` : html`
            ${this.open === n.id ? nothing : html`<button class="small" @click=${() => this.show(n)}>${t('suggest.show')}</button>`}
            <button class="small" @click=${() => this.accept(n)}>${t('suggest.all_here')}</button>`}
          <button class="small" @click=${() => this.skip(n)}>${t('suggest.skip')}</button>
        </div>
        ${this.open === n.id && this.links && !n.read_only ? html`
          ${tickList(this.links, this.picked, (x) => this.toggle(x))}
          <button class="primary" ?disabled=${!this.picked.size} @click=${() => this.accept(n, [...this.picked])}>${t('suggest.link_these', { n: this.picked.size })}</button>` : nothing}
      </div>`)}
      ${this.skipped.length ? html`<button class="link" @click=${() => { this.skipped = []; this.reload(); }}>${t('suggest.unskip', { n: this.skipped.length })}</button>` : nothing}`;
  }
}
customElements.define('gtd-notes-links', NotesLinks);

// ---- thin notes ----

class NotesThin extends View {
  static properties = { data: { state: true }, ticked: { state: true } };

  async reload() {
    const d = await this.run(() => store.thinNotes());
    if (!d) return;
    const first = !this.data;
    this.data = d;
    const all = new Set([...d.thin.map((n) => n.id), ...d.near.map((p) => p.b.id)]);
    // Only what has nothing in it at all starts ticked.
    this.ticked = first ? new Set(d.thin.filter((n) => n.pre).map((n) => n.id)) : new Set([...this.ticked].filter((id) => all.has(id)));
  }

  toggle(id) {
    const s = new Set(this.ticked);
    if (!s.delete(id)) s.add(id);
    this.ticked = s;
  }

  // The ticked notes are put away at once; Undo brings them back.
  async putAway(state) {
    const d = this.data;
    const notes = [...d.thin, ...d.near.map((p) => p.b)].filter((n, i, a) => this.ticked.has(n.id) && a.findIndex((x) => x.id === n.id) === i);
    const done = [];
    for (const n of notes) {
      if (await this.run(() => store.transition(n, state))) done.push(n);
    }
    this.ticked = new Set();
    const undo = async () => {
      for (const n of done) {
        const now = await store.item(n.id);
        await store.transition(now, n.state);
      }
    };
    toast(t(state === 'trashed' ? 'thin.trashed' : 'search.archived_all', { n: done.length }), false, { label: t('action.undo'), run: undo });
  }

  async keep(n) {
    if (await this.run(() => store.keepThin(n.id, true))) this.reload();
  }

  row(n, why) {
    return html`<li class="thin-row">
      <input type="checkbox" aria-label=${shown(n)} .checked=${this.ticked.has(n.id)} @change=${() => this.toggle(n.id)}>
      <span class="what">
        <a class="title" href=${'i/' + n.id}>${shown(n)}</a>
        <span class="why">${why}</span>
        ${n.excerpt && !veiled(n) ? html`<span class="excerpt">${n.excerpt}</span>` : nothing}
        <span class="meta">
          ${(n.flags || []).map((f) => html`<span class="chip waiting">${t('thin.flag.' + f)}</span>`)}
          <span class="when">${fmtDate(n.created.slice(0, 10))} · ${where(n)}</span>
        </span>
      </span>
      <button class="small" title=${t('thin.keep_hint')} @click=${() => this.keep(n)}>${t('thin.keep')}</button>
    </li>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const n = this.ticked.size;
    return html`
      ${backline()}
      <h1>${t('thin.title')}</h1>
      <p class="hint">${t('thin.rule', { n: d.min_words })}</p>
      <div class="buttons thin-actions">
        <button class="primary" ?disabled=${!n} @click=${() => this.putAway('archived')}>${t('thin.archive', { n })}</button>
        <button ?disabled=${!n} @click=${() => this.putAway('trashed')}>${t('thin.trash', { n })}</button>
        ${d.kept ? html`<button class="link" @click=${async () => { if (await this.run(() => store.forgetKept())) this.reload(); }}>${t('thin.forget', { n: d.kept })}</button>` : nothing}
      </div>
      ${d.thin.length ? html`<ul class="thin-list">${d.thin.map((x) => this.row(x,
        x.reason === 'duplicate' && x.of ? t('thin.reason.duplicate', { title: x.of.title }) : t('thin.reason.' + x.reason, { n: x.words, title: '' })))}</ul>`
        : html`<p class="empty">${t('thin.none')}</p>`}
      <h2>${t('thin.near')}</h2>
      ${d.near_state !== 'ok' ? html`<p class="notice">${t('thin.near_off')} · ${t('ai.state.' + d.near_state)}</p>` : nothing}
      ${d.near.length ? html`<p class="hint">${t('thin.near_how')}</p>
        <ul class="thin-list">${d.near.map((p) => this.row(p.b, html`${t('thin.near_of')} <a href=${'i/' + p.a.id}>${shown(p.a)}</a>`))}</ul>`
        : d.near_state === 'ok' ? html`<p class="empty">${t('thin.near_none')}</p>` : nothing}`;
  }
}
customElements.define('gtd-notes-thin', NotesThin);
