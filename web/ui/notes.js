// Notes: the home of note-taking. All notes of your spaces, newest first, and
// a second tab for ideas (someday themes and someday actions). Also the help
// page, which shows the tutorial.
import { store } from './store.js';
import { t, fmtTime } from './i18n.js';
import { View, html, nothing, row, select, go, ages, shown } from './widgets.js';

// newNote creates a note and opens it in the editor. Inside a project it is
// filed there; otherwise it starts unsorted in the personal space.
export async function newNote(space, project) {
  const res = await store.create(space || store.me.user.id, {
    kind: 'note', state: project || (space && space !== store.me.user.id) ? 'filed' : 'unsorted', project: project || '',
    title: t('note.new_title', { date: fmtTime(new Date().toISOString()) }),
  });
  go('/i/' + res.ops[0].item + '?edit=1');
}

const STATES = ['', 'unsorted', 'filed', 'archived'];

const PAGE = 50; // notes per page, as the server sends them

class Notes extends View {
  static keep = ['tab', 'state', 'project', 'source', 'q', 'similar', 'meaning', 'pages'];
  static properties = {
    tab: { state: true }, state: { state: true }, project: { state: true }, source: { state: true }, q: { state: true }, similar: { state: true }, meaning: { state: true },
    data: { state: true }, ideas: { state: true },
  };

  constructor() {
    super();
    this.tab = new URLSearchParams(location.search).get('tab') === 'ideas' ? 'ideas' : 'notes';
    this.state = this.project = this.source = this.q = this.similar = '';
  }

  async reload() {
    if (this.tab === 'ideas') {
      this.ideas = await this.run(() => store.ideas());
    } else {
      // The list comes in pages. As many as were loaded before are loaded
      // again, so that coming back finds the list as long as it was.
      const want = (this.pages || 1) * PAGE;
      let data = null;
      while (!data || data.notes.length < Math.min(want, data.total)) {
        const offset = data ? data.notes.length : 0;
        const part = await this.run(() => store.notes({ ...this.filter(), offset: offset || '', limit: Math.min(200, want - offset) }));
        if (!part) return;
        data = data ? { ...part, notes: [...data.notes, ...part.notes] } : part;
        if (!part.notes.length) break;
      }
      this.data = data;
    }
  }

  filter() {
    return { state: this.state, project: this.project, source: this.source, q: this.q, similar: this.similar, meaning: this.meaning ? '1' : '' };
  }

  // The next page, when the end of the list comes into view or on its button.
  async more() {
    const d = this.data;
    if (this._more || !d || d.notes.length >= d.total) return;
    this._more = true;
    const part = await this.run(() => store.notes({ ...this.filter(), offset: d.notes.length }));
    this._more = false;
    if (!part || d !== this.data) return;
    this.pages = Math.ceil((d.notes.length + part.notes.length) / PAGE);
    this.data = { ...part, notes: [...d.notes, ...part.notes] };
  }

  updated() {
    const el = this.querySelector('button[name=more-notes]');
    if (el === this._moreEl) return;
    this._seen?.disconnect();
    this._moreEl = el;
    if (!el || !window.IntersectionObserver) return;
    this._seen = new IntersectionObserver((list) => { if (list.some((x) => x.isIntersecting)) this.more(); }, { rootMargin: '600px' });
    this._seen.observe(el);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this._seen?.disconnect();
    this._moreEl = null;
  }

  set(key, value) {
    this[key] = value;
    if (key !== 'tab') this.pages = 1;
    this.reload();
  }

  // Typing filters by words. Enter also looks for what is meant: notes that
  // say the same in other words follow the ones that contain the words.
  search(e) {
    clearTimeout(this._wait);
    const q = e.target.value;
    this.meaning = false;
    this._wait = setTimeout(() => this.set('q', q), 200);
  }
  byMeaning(e) {
    if (e.key !== 'Enter') return;
    clearTimeout(this._wait);
    this.q = e.target.value;
    this.set('meaning', !!this.q.trim());
  }

  notesTab() {
    const d = this.data;
    if (!d) return nothing;
    const total = Object.values(d.counts).reduce((a, b) => a + b, 0);
    return html`
      <div class="filters notes-filters">
        <span class="notes-find">
          <input type="search" .value=${this.q || ''} placeholder=${t('notes.filter')} @input=${(e) => this.search(e)} @keydown=${(e) => this.byMeaning(e)}>
          <button class="primary" title=${t('notes.search_hint')} @click=${() => { clearTimeout(this._wait); this.set('meaning', !!(this.q || '').trim()); }}>${t('nav.search')}</button>
          ${store.me.ai?.on ? html`<button ?disabled=${!(this.q || '').trim()} title=${t('ask.hint', { model: store.me.ai.name })}
            @click=${() => this.querySelector('gtd-ask')?.askText((this.q || '').trim())}>✦ ${t('ask.ask')}</button>` : nothing}
        </span>
        <div class="tabs">${STATES.map((s) => html`
          <button class=${this.state === s ? 'on' : ''} @click=${() => this.set('state', s)}>
            ${s ? t('state.' + s) : t('notes.all')} <span class="n">${s ? d.counts[s] || 0 : total}</span></button>`)}</div>
        ${d.counts.unsorted > 1 ? html`<a class="button" href="sweep">${t('notes.sweep', { n: d.counts.unsorted })}</a>` : nothing}
        ${select(d.projects, this.project, (v) => this.set('project', v), t('board.all_projects'))}
        ${d.sources?.length ? select(d.sources.map((s) => ({ id: s, title: s })), this.source, (v) => this.set('source', v), t('docs.all_sources')) : nothing}
      </div>
      <div class="notes-tools">
        <a class="button" href="notes/map">${t('map.title')}</a>
        <a class="button" href="notes/links">${t('suggest.title')}</a>
        <a class="button" href="notes/thin">${t('thin.title')}</a>
      </div>
      <gtd-ask></gtd-ask>
      ${d.similar ? html`<p class="notice similar-to">
        <span>${t('notes.similar_to', { title: d.similar.title })}${d.similar.state === 'ok' ? '' : ' · ' + t('ai.state.' + d.similar.state)}</span>
        <button @click=${() => this.set('similar', '')}>${t('notes.similar_clear')}</button></p>` : nothing}
      ${d.meaning && d.meaning.state !== 'ok' ? html`<p class="notice">${t('notes.meaning_off')} · ${t('ai.state.' + d.meaning.state)}</p>` : nothing}
      ${d.notes.map((n, i) => html`
        ${d.meaning && n.score && !d.notes[i - 1]?.score ? html`<p class="notes-divider">${t('notes.by_meaning')}</p>` : nothing}
        <a class="note-card ${n.this ? 'this-note' : ''}" href=${'i/' + n.id}>
          <span class="title">${shown(n)}</span>
          ${n.excerpt ? html`<span class="excerpt">${n.excerpt}</span>` : nothing}
          <span class="meta">
            ${n.confidential ? html`<span class="chip confidential">${t('note.confidential')}</span>` : nothing}
            ${n.state === 'unsorted' ? html`<span class="chip waiting">${t('state.unsorted')}</span>` : nothing}
            ${n.state === 'archived' ? html`<span class="chip state s-archived">${t('state.archived')}</span>` : nothing}
            ${n.project_title ? html`<span class="chip project">${n.project_title}</span>` : nothing}
            ${n.area_title ? html`<span class="chip context">${n.area_title}</span>` : nothing}
            ${store.me.spaces.length > 1 ? html`<span class="chip">${n.space_name}</span>` : nothing}
            ${n.attachments ? html`<span class="chip">${t('item.files', { n: n.attachments })}</span>` : nothing}
            ${n.this ? html`<span class="chip owner">${t('notes.similar_this')}</span>` : nothing}
            ${n.score ? html`<span class="chip link">${Math.round(n.score * 100)}%</span>` : nothing}
            ${ages(n)}
            ${n.this ? nothing : html`<button class="similar" title=${t('notes.similar')} @click=${(e) => { e.preventDefault(); this.set('similar', n.id); window.scrollTo(0, 0); }}>≈ ${t('notes.similar')}</button>`}
          </span>
        </a>`)}
      ${d.notes.length < d.total ? html`<p class="more-notes"><button name="more-notes" @click=${() => this.more()}>${t('notes.more', { n: d.total - d.notes.length })}</button></p>` : nothing}
      ${d.notes.filter((n) => !n.this).length ? nothing : html`<p class="empty">${t(d.similar ? 'notes.similar_none' : 'notes.empty')}</p>`}`;
  }

  ideasTab() {
    const d = this.ideas;
    if (!d) return nothing;
    const move = (b, state) => this.run(() => store.transition(b, state));
    return html`
      <h2>${t('ideas.themes')}</h2>
      ${d.themes.map((p) => row(p, { href: '/p/' + p.id, area: true, ages: true, actions: html`
        <span class="chip">${t('ideas.notes', { n: p.notes || 0 })}</span>
        <button @click=${() => move(p, 'active')}>${t('transition.active')}</button>
        <button @click=${() => move(p, 'dropped')}>${t('transition.dropped')}</button>` }))}
      ${d.themes.length ? nothing : html`<p class="empty">${t('ideas.no_themes')}</p>`}
      <h2>${t('ideas.actions')}</h2>
      ${d.actions.map((a) => row(a, { ages: true, actions: html`
        <button @click=${() => move(a, 'next')}>${t('transition.next')}</button>
        <button @click=${() => move(a, 'dropped')}>${t('transition.dropped')}</button>` }))}
      ${d.actions.length ? nothing : html`<p class="empty">${t('ideas.no_actions')}</p>`}`;
  }

  render() {
    const tab = (key) => html`<button class=${this.tab === key ? 'on' : ''} @click=${() => this.set('tab', key)}>${t('notes.tab.' + key)}</button>`;
    return html`
      <header class="bar">
        <h1>${t('nav.notes')}</h1>
        <div class="tabs">${tab('notes')}${tab('ideas')}</div>
        <button class="primary" @click=${() => this.run(() => newNote('', this.project))}>${t('note.new')}</button>
        ${store.me.spaces.some((sp) => sp.docs) ? select(store.me.spaces.filter((sp) => sp.docs).map((sp) => ({ id: sp.id, title: sp.name })), '',
          (v) => v && this.run(() => newNote(v)), t('note.new_in')) : nothing}
      </header>
      ${this.tab === 'ideas' ? this.ideasTab() : this.notesTab()}`;
  }
}
customElements.define('gtd-notes', Notes);

// Help: the manual (a reference by topic, with its contents and a filter) and
// the introduction to the method. Both are Markdown the server renders.
class Help extends View {
  static keep = ['doc', 'q'];
  static properties = { html: { state: true }, doc: { state: true }, q: { state: true }, toc: { state: true } };

  constructor() {
    super();
    this.doc = 'manual';
    this.q = '';
  }

  // A link may name the document: help?doc=intro opens Getting started.
  connectedCallback() {
    if (new URLSearchParams(location.search).get('doc') === 'intro' && !history.state?.view) this.doc = 'intro';
    super.connectedCallback(); // loads the document: the choice comes first
  }

  async reload() {
    const res = await this.run(() => store.help(this.doc));
    if (res) this.html = res.html;
  }

  show(doc) {
    this.doc = doc;
    this.q = '';
    this.html = '';
    this.reload();
  }

  // After the text is in the page: its headings get addresses and become the
  // contents, and the filter hides the sections that do not have the words.
  updated(changed) {
    if (!changed.has('html') && !changed.has('q')) return;
    const body = this.querySelector('article');
    if (!body) return;
    const words = (this.q || '').toLowerCase().split(/\s+/).filter(Boolean);
    const toc = [];
    let section = [], head = null;
    const close = () => {
      if (!head) return;
      const text = section.map((el) => el.textContent.toLowerCase()).join(' ');
      const hit = words.every((w) => text.includes(w));
      section.forEach((el) => { el.hidden = !hit; });
      if (hit) toc.push({ id: head.id, title: head.textContent });
    };
    [...body.children].forEach((el, n) => {
      if (el.tagName === 'H2') {
        close();
        head = el;
        el.id = 'h-' + n;
        section = [];
      }
      if (head) section.push(el);
    });
    close();
    if (JSON.stringify(toc) !== JSON.stringify(this.toc)) this.toc = toc;
  }

  jump(e, id) {
    e.preventDefault();
    this.querySelector('#' + id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }

  render() {
    return html`
      <header class="bar">
        <h1>${t('nav.help')}</h1>
        <div class="tabs">
          <button class=${this.doc === 'manual' ? 'on' : ''} @click=${() => this.show('manual')}>${t('help.manual')}</button>
          <button class=${this.doc === 'intro' ? 'on' : ''} @click=${() => this.show('intro')}>${t('help.intro')}</button>
        </div>
        <input class="help-find" type="search" .value=${this.q || ''} placeholder=${t('help.filter')} @input=${(e) => { this.q = e.target.value; }}>
      </header>
      <div class="help-cols">
        <div class="help-toc" role="navigation" aria-label=${t('help.contents')}>
          ${(this.toc || []).map((h) => html`<a href=${'#' + h.id} @click=${(e) => this.jump(e, h.id)}>${h.title}</a>`)}
          ${this.q && !(this.toc || []).length ? html`<p class="empty">${t('help.nothing')}</p>` : nothing}
        </div>
        <article class="body help" .innerHTML=${this.html || ''}></article>
      </div>`;
  }
}
customElements.define('gtd-help', Help);
