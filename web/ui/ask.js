// Ask your notes: a question, answered on request from your own notes, with
// the notes the answer rests on. The last question and its answer stay for
// this browser tab, so that looking at a source and coming back loses nothing.
import { store } from './store.js';
import { t, fmtDate } from './i18n.js';
import { View, html, nothing } from './widgets.js';

const KEY = 'gtd.ask';

class Ask extends View {
  static properties = { q: { state: true }, res: { state: true }, asking: { state: true }, armed: { state: true }, open: { state: true } };

  constructor() {
    super();
    this.q = '';
    try {
      const kept = JSON.parse(sessionStorage.getItem(KEY));
      if (kept) [this.q, this.res] = [kept.q || '', kept.res || null];
    } catch { /* private browsing */ }
  }

  keepIt() {
    try { sessionStorage.setItem(KEY, JSON.stringify({ q: this.q, res: this.res })); } catch { /* private browsing */ }
  }

  async ask(e) {
    e.preventDefault();
    const q = this.q.trim();
    if (!q || this.asking) return;
    this.asking = true;
    this.armed = false;
    const res = await this.run(() => store.ask(q));
    this.asking = false;
    if (!res) return;
    this.res = res;
    this.keepIt();
  }

  clear() {
    this.q = '';
    this.res = null;
    this.keepIt();
  }

  answer() {
    const r = this.res;
    if (!r) return nothing;
    if (r.state !== 'ok') return html`<p class="notice">${t('ask.no_index')} ${t('ai.state.' + r.state)}</p>`;
    if (!r.html) {
      return html`<p class="notice">${t('ask.none')}${r.skipped ? ' ' + t('ask.skipped', { n: r.skipped }) : ''}</p>`;
    }
    return html`
      <div class="notice answer"><label>✦ ${t('ask.answer')}</label>
        <div class="body" .innerHTML=${r.html}></div>
        <div class="related"><label>${t('ask.sources')}</label>
          ${r.sources.map((s) => html`<a class="chip link" data-state=${s.state} href=${'i/' + s.id}>[${s.n}] ${s.title} · ${fmtDate(s.written)}</a>`)}</div>
        ${r.skipped ? html`<small>${t('ask.skipped', { n: r.skipped })}</small>` : nothing}
        ${r.same ? html`<small>${t('ask.same', { n: r.same })}</small>` : nothing}
        <button class="link" @click=${() => this.clear()}>${t('action.close')}</button>
      </div>`;
  }

  render() {
    if (!store.me.ai?.on) return nothing;
    // Closed, it is one button among the page's tools: the field people type
    // into on this page is the filter. It opens on request, and stays open
    // while there is a question or an answer.
    if (!this.open && !this.q && !this.res && !this.asking) {
      return html`<button class="button ask-open" title=${t('ask.hint', { model: store.me.ai.name })}
        @click=${async () => { this.open = true; await this.updateComplete; this.querySelector('form.ask input')?.focus(); }}>✦ ${t('ask.open')}</button>`;
    }
    return html`
      <form class="ask" @submit=${(e) => this.ask(e)}>
        <input type="text" maxlength="1000" placeholder=${t('ask.placeholder')} .value=${this.q} @input=${(e) => { this.q = e.target.value; }}
          title=${t('ask.hint', { model: store.me.ai.name })}
          @keydown=${(e) => {
            // Enter does not send anything to a model: it goes to the button,
            // which says where the question goes. Pressing that is the request.
            if (e.key === 'Escape' && !this.q.trim()) { this.open = false; return; }
            if (e.key !== 'Enter') return;
            e.preventDefault();
            if (this.q.trim()) { this.armed = true; this.querySelector('button[type=submit]').focus(); }
          }}>
        <button type="submit" ?disabled=${this.asking || !this.q.trim()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('ask.ask')}</button>
        <button type="button" title=${t('action.cancel')} aria-label=${t('action.cancel')} ?disabled=${this.asking}
          @click=${() => { this.q = ''; this.res = null; this.armed = false; this.open = false; try { sessionStorage.removeItem(KEY); } catch { /* private browsing */ } }}>×</button>
      </form>
      ${this.armed && !this.asking && !this.res ? html`<p class="ask-hint"><small>${t('ask.confirm', { model: store.me.ai.name })}</small></p>` : nothing}
      ${this.answer()}`;
  }
}
customElements.define('gtd-ask', Ask);
