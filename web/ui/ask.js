// Ask your notes: a question, answered on request from your own notes, with
// the notes the answer rests on. The last question and its answer stay for
// this browser tab, so that looking at a source and coming back loses nothing.
import { store } from './store.js';
import { t, fmtDate } from './i18n.js';
import { View, html, nothing } from './widgets.js';

const KEY = 'gtd.ask';

class Ask extends View {
  static properties = { q: { state: true }, res: { state: true }, asking: { state: true } };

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

  // askText asks what another field holds: the Notes page has one field for
  // finding and for asking, and its Ask button comes here.
  askText(q) {
    this.q = q;
    return this.ask();
  }

  async ask(e) {
    e?.preventDefault();
    const q = this.q.trim();
    if (!q || this.asking) return;
    this.asking = true;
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

  // It has no field of its own: the Notes page has one field for finding
  // and for asking. Here is the answer, and that it is being asked for.
  render() {
    if (!store.me.ai?.on) return nothing;
    return html`${this.asking ? html`<p class="notice">✦ ${t('tasklines.asking')}</p>` : nothing}${this.answer()}`;
  }
}
customElements.define('gtd-ask', Ask);
