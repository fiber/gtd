// Capture: one text field, camera, file. Enter submits and the field is empty
// again, with a brief confirmation and nothing else (D-02).
import { store } from './store.js';
import { t } from './i18n.js';
import { View, html, nothing, icon, stateChip, toast, go, chips, privacy, pastedFiles, fileChips, logo } from './widgets.js';

class Capture extends View {
  static properties = { files: { state: true }, split: { state: true }, done: { state: true }, busy: { state: true }, similar: { state: true }, private: { state: true }, to: { state: true } };

  constructor() {
    super();
    this.files = [];
    this.to = ''; // here, in the personal inbox
    // Privacy mode (the switch is in the title bar): nothing from the past
    // appears on this screen.
    this.private = privacy.on;
    this._privacy = (e) => {
      this.private = e.detail;
      clearTimeout(this._lookup);
      this.similar = null;
      if (!this.private) this.lookup();
    };
  }

  connectedCallback() {
    super.connectedCallback();
    window.addEventListener('gtd-privacy', this._privacy);
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener('gtd-privacy', this._privacy);
  }

  firstUpdated() { this.field.focus(); }

  // Where a capture can go besides the personal inbox here: a shared space
  // (Clarify then proposes it) or the inbox on a linked server. Values are
  // "space:<id>" and "link:<name>"; '' is here.
  get places() {
    const me = store.me;
    const out = [{ value: '', label: 'capture.here' }];
    if (!me) return out; // the session just ended: the login page is about to take over
    for (const sp of me.spaces) if (sp.id !== me.user.id) out.push({ value: 'space:' + sp.id, text: sp.name });
    for (const name of me.links || []) out.push({ value: 'link:' + name, text: '→ ' + name });
    return out;
  }
  // The other people with an account here: a capture can go straight into
  // one's inbox ("user:<id>").
  get people() {
    return Object.entries(store.me?.names || {}).map(([id, name]) => ({ id, name })).filter((p) => (store.me.users || []).includes(p.name)).sort((a, b) => a.name.localeCompare(b.name));
  }
  get dest() {
    const [kind, ...rest] = this.to.split(':');
    return this.to ? { [kind]: rest.join(':') } : {};
  }
  get field() { return this.querySelector('textarea'); }

  onKey(e) {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { // capture and decide right away
      e.preventDefault();
      this.submit(false, true);
    } else if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      this.submit();
    }
  }

  // A paste of several lines asks once: one item or one per line?
  // A pasted image (a screenshot from the clipboard) or file is attached.
  onPaste(e) {
    const files = pastedFiles(e.clipboardData);
    if (files.length) {
      e.preventDefault();
      this.files = [...this.files, ...files];
      return;
    }
    const text = e.clipboardData?.getData('text') || '';
    const lines = text.split('\n').map((l) => l.trim()).filter(Boolean);
    if (lines.length > 1 && !this.field.value.trim()) {
      e.preventDefault();
      this.field.value = text.trim();
      this.split = lines;
      this.grow();
    }
  }

  // While typing, look for what is already there: the same thought from last
  // week is better continued than captured twice. It never gets in the way:
  // Enter captures, whatever is shown.
  lookup() {
    clearTimeout(this._lookup);
    const text = this.field.value.trim();
    if (this.private || text.length < 8 || text.includes('\n')) {
      this.similar = null;
      return;
    }
    this._lookup = setTimeout(async () => {
      try {
        const res = await store.search(text);
        if (this.private || this.field.value.trim() !== text) return; // switched off or typed on meanwhile
        this.similar = res.hits.filter((h) => h.state !== 'trashed').slice(0, 4);
      } catch { /* suggestions are optional */ }
    }, 350);
  }

  // Add what was typed to an existing item's thread instead of capturing it.
  async addTo(hit) {
    const text = this.field.value.trim();
    if (!text) return;
    await this.run(async () => {
      await store.comment(hit, text);
      this.field.value = '';
      this.similar = null;
      this.grow();
      toast(t('capture.added', { title: hit.title }));
    });
    this.field.focus();
  }

  grow() {
    const f = this.field;
    f.style.height = 'auto';
    f.style.height = f.scrollHeight + 'px';
  }

  onDrop(e) {
    const files = pastedFiles(e.dataTransfer);
    if (!files.length) return;
    e.preventDefault();
    this.files = [...this.files, ...files];
  }

  addFiles(e) {
    this.files = [...this.files, ...e.target.files];
    e.target.value = '';
  }

  // submit captures what is in the box. With clarify it is captured as one
  // item and Clarify opens on it at once, ahead of the rest of the inbox.
  async submit(asLines, clarify) {
    const text = this.field.value.trim();
    if ((!text && !this.files.length) || this.busy) return;
    if (this.split && asLines === undefined) return; // answer the question first
    this.busy = true;
    let made = null;
    const to = this.dest;
    await this.run(async () => {
      if (asLines) {
        for (const line of this.split) made = await store.capture(line, null, to);
      } else {
        made = await store.capture(text, this.files, to);
      }
      this.waits = !!made?.queued; // no connection: it is kept here and sent later
      // The next thought is private again unless it is sent elsewhere on purpose.
      this.to = '';
      this.sent = to.link || made?.sent || '';
      this.field.value = '';
      this.files = [];
      this.split = null;
      this.similar = null;
      clearTimeout(this._lookup);
      this.grow();
      this.done = true;
      clearTimeout(this._done);
      this._done = setTimeout(() => { this.done = false; }, 1500);
    });
    this.busy = false;
    if (clarify && made?.id && !made.sent) {
      go('/clarify?item=' + encodeURIComponent(made.id));
      return;
    }
    this.field.focus();
  }

  render() {
    return html`
      <p class="capture-brand">${logo(34)}gtd</p>
      ${this.places.length > 1 || this.people.length ? html`
        <div class="capture-to" title=${t('capture.to_hint')}>
          ${chips(this.places, [this.to], (v) => { this.to = v; this.field.focus(); })}
          ${this.people.length ? html`<select class=${this.to.startsWith('user:') ? 'on' : ''} aria-label=${t('capture.to_person')}
            @change=${(e) => { this.to = e.target.value; this.field.focus(); }}>
            <option value="" ?selected=${!this.to.startsWith('user:')}>${t('capture.to_person')}</option>
            ${this.people.map((p) => html`<option value=${'user:' + p.id} ?selected=${this.to === 'user:' + p.id}>→ ${p.name}</option>`)}
          </select>` : nothing}
        </div>` : nothing}
      <section class="capture">
        <textarea rows="1" placeholder=${t('capture.placeholder')} aria-label=${t('nav.capture')}
          @keydown=${(e) => this.onKey(e)} @paste=${(e) => this.onPaste(e)} @drop=${(e) => this.onDrop(e)} @dragover=${(e) => { if (e.dataTransfer?.types?.includes('Files')) e.preventDefault(); }} @input=${() => { this.grow(); this.lookup(); if (this.split) this.split = null; }}></textarea>
        ${this.split ? html`
          <div class="buttons">
            <span>${t('capture.split_question')}</span>
            <button class="primary" @click=${() => this.submit(false)}>${t('capture.one_item')}</button>
            <button @click=${() => this.submit(true)}>${t('capture.n_items', { n: this.split.length })}</button>
          </div>` : nothing}
        <div class="capture-bar">
          <label class="iconbtn" title=${t('capture.camera')}>${icon.camera}
            <input type="file" accept="image/*" capture hidden @change=${(e) => this.addFiles(e)}></label>
          <label class="iconbtn" title=${t('capture.file')}>${icon.clip}
            <input type="file" multiple hidden @change=${(e) => this.addFiles(e)}></label>
          ${fileChips(this.files, (i) => { this.files = this.files.filter((_, j) => j !== i); })}
          <span class="capture-go">
          <span class="captured ${this.done ? 'show' : ''}" role="status">${this.done ? (this.waits ? t('offline.captured') : this.sent ? t('capture.sent', { name: this.sent }) : t('capture.done')) : ''}</span>
          <button ?disabled=${this.busy || this.to.startsWith('link:') || this.to.startsWith('user:')} title=${t('capture.clarify_hint')} @click=${() => this.submit(false, true)}>${t('capture.clarify')}</button>
          <button class="primary" ?disabled=${this.busy} @click=${() => this.submit()}>${t('capture.submit')}</button>
          </span>
        </div>
      </section>
      <p class="capture-hint hint">${t('capture.hint')}</p>
      ${store.me?.new ? html`<p class="capture-new">${t('capture.new_here')} <a href="help?doc=intro">${t('help.intro')}</a></p>` : nothing}
      ${this.similar?.length ? html`
        <section class="capture-similar">
          <label>${t('capture.similar')}</label>
          ${this.similar.map((h) => html`
            <div class="row">
              <span class="mark" data-kind=${h.kind} data-state=${h.state}></span>
              <a class="row-main" href=${'i/' + h.id}><span class="title">${h.title}</span>
                <span class="meta">${stateChip(h.state)}</span></a>
              <span class="row-actions"><button @click=${() => this.addTo(h)}>${t('capture.add_to')}</button></span>
            </div>`)}
        </section>` : nothing}`;
  }
}
customElements.define('gtd-capture', Capture);
