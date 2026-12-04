// The trash: what was thrown away, the last first, with the day each goes
// for good and a way back. The list comes from the server.
import { store } from './store.js';
import { t, fmtDate, fmtAgo } from './i18n.js';
import { View, html, nothing, toast, shown } from './widgets.js';

class Trash extends View {
  static properties = { data: { state: true } };

  async reload() {
    const res = await this.run(() => store.trash());
    if (res) this.data = res;
  }

  async restore(x) {
    const res = await this.run(() => store.transition(x, x.restore));
    if (res) toast(t('trash.restored'));
    this.reload();
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    return html`
      <h1>${t('trash.title')}</h1>
      <p class="hint">${t('trash.about', { days: d.days })}</p>
      ${d.items.length ? d.items.map((x) => html`
        <div class="row">
          <span class="mark" data-kind=${x.kind} data-state=${x.state}></span>
          <a class="row-main" href=${'i/' + x.id}>
            <span class="title">${shown(x)}</span>
            <span class="meta"><span class="chip">${t('kind.' + x.kind)}</span><span class="chip">${fmtAgo(x.trashed)}</span>
              <span class="chip waits">${t('trash.goes', { date: fmtDate(x.expunges) })}</span></span>
          </a>
          ${x.restore ? html`<span class="row-actions"><button @click=${() => this.restore(x)}>${t('transition.restore')}</button></span>` : nothing}
        </div>`) : html`<p class="empty">${t('trash.empty')}</p>`}
      ${d.more ? html`<p class="hint">${t('trash.more')}</p>` : nothing}`;
  }
}
customElements.define('gtd-trash', Trash);
