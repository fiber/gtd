// Recent changes: what the user did last, newest first, each with a way
// back where there is one. The list and whether a change can be taken back
// come from the server; this page shows them and asks.
import { store } from './store.js';
import { t, fmtAgo, fmtTime } from './i18n.js';
import { View, html, nothing, toast } from './widgets.js';

class Recent extends View {
  static properties = { data: { state: true }, busy: { state: true } };

  async reload() {
    const res = await this.run(() => store.recent());
    if (res) this.data = res;
  }

  async undo(e) {
    this.busy = e.id;
    const res = await this.run(() => store.undoRecent(e.id));
    this.busy = '';
    if (res) toast(t('recent.undone'));
    this.reload();
  }

  what(e) {
    const arrow = (a, b) => html`${a || '–'} <span class="to">→</span> ${b || '–'}`;
    switch (e.what) {
      case 'created': return html`${t('recent.created')}${e.kind ? html` · ${t('kind.' + e.kind)}` : nothing}`;
      case 'state': return arrow(t('state.' + e.from), t('state.' + e.to));
      case 'comment': return html`${t('recent.comment')}: ${e.text}`;
      case 'comment_deleted': return t('recent.comment_deleted');
      case 'attached': return html`${t('recent.attached')}: ${e.text}`;
      case 'detached': return html`${t('recent.detached')}: ${e.text}`;
      default: return (e.fields || []).map((f, i) => html`${i ? '; ' : ''}<b>${f.label}</b>${f.old || f.new ? html`: ${arrow(f.old, f.new)}` : nothing}`);
    }
  }

  render() {
    const d = this.data;
    return html`
      <header class="bar"><h1>${t('recent.title')}</h1></header>
      <p class="hint">${t('recent.about')}</p>
      ${!d ? nothing : d.entries.length ? d.entries.map((e) => html`
        <div class="row recent ${e.gone ? 'finished' : ''}">
          <span class="row-main">
            <span class="title">${e.item && !e.gone ? html`<a href=${'i/' + e.item}>${e.title}</a>` : e.title || t('item.unavailable')}</span>
            <span class="meta"><span class="when" title=${fmtTime(e.ts)}>${fmtAgo(e.ts)}</span> <span class="what">${this.what(e)}</span></span>
          </span>
          ${e.can_undo ? html`<button ?disabled=${this.busy === e.id} @click=${() => this.undo(e)}>${t('action.undo')}</button>` : nothing}
        </div>`) : html`<p class="empty">${t('recent.none')}</p>`}`;
  }
}
customElements.define('gtd-recent', Recent);
