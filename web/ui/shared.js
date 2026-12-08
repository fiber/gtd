// Everything that is shared with you: the items of others you may read and
// write in the thread of. The inbox tells of what is new; this is the list.
import { store } from './store.js';
import { t, fmtTime } from './i18n.js';
import { View, html, nothing, who } from './widgets.js';

class Shared extends View {
  static properties = { data: { state: true } };

  async reload() {
    const res = await this.run(() => store.shared());
    if (res) this.data = res;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    return html`
      <header class="bar"><h1>${t('share.list')}</h1></header>
      <p class="hint">${t('share.list_hint')}</p>
      ${d.items.length ? d.items.map((x) => html`
        <div class="row">
          <span class="mark" data-kind=${x.kind} data-state=${x.state}></span>
          <a class="row-main" href=${'i/' + x.id}><span class="title">${x.title}</span>
            <span class="meta"><span class="chip">${t('kind.' + x.kind)}</span><span class="chip">${who('@' + x.by)}</span><span class="chip">${fmtTime(x.updated)}</span></span></a>
        </div>`) : html`<p class="empty">${t('share.list_empty')}</p>`}`;
  }
}
customElements.define('gtd-shared', Shared);
