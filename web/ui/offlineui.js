// Settings › Offline: what this device keeps, how much, what the bound left
// out, what waits to be sent; fetch it again, or remove it (OFFLINE.md §1).
import { html, nothing } from 'lit';
import { store, net } from './store.js';
import { t, fmtAgo } from './i18n.js';
import { View, toast } from './widgets.js';

const mb = (n) => (n / (1 << 20)).toFixed(n < (1 << 20) / 10 ? 2 : 1);

class Offline extends View {
  static properties = { info: { state: true }, sure: { state: true }, busy: { state: true } };

  connectedCallback() {
    super.connectedCallback();
    this._net = () => this.reload();
    window.addEventListener('gtd-net', this._net);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener('gtd-net', this._net);
  }

  async reload() {
    const info = await store.offlineInfo();
    // What the browser says this app uses in all, the app's own files included.
    try { info.used = (await navigator.storage.estimate()).usage; } catch { /* not told */ }
    this.info = info;
  }

  async refresh() {
    this.busy = true;
    await store.sync(true);
    this.busy = false;
    await this.reload();
    toast(t(net.offline ? 'net.offline' : 'offline.refreshed'), net.offline);
  }

  async remove() {
    if (!this.sure) { this.sure = true; return; }
    this.sure = false;
    await store.forgetDevice();
    await this.reload();
    toast(t('offline.removed'));
  }

  render() {
    const i = this.info;
    if (!i) return nothing;
    const s = i.sync;
    return html`
      <h2 id="offline">${t('offline.title')}</h2>
      <p class="hint">${t('offline.what', { days: s?.days ?? 90, max: s?.max_notes ?? 300 })}</p>
      <p>${t('offline.used', { n: i.count, mb: mb(i.bytes) })}
        ${s ? t('offline.fetched', { ago: fmtAgo(new Date(s.at).toISOString()) }) : t('offline.never_fetched')}
        ${i.used ? t('offline.used_all', { mb: mb(i.used) }) : nothing}</p>
      ${s?.notes ? html`<p>${t('offline.notes_kept', { kept: s.notes.kept, all: s.notes.kept + s.notes.left })}
        ${s.notes.left ? t('offline.notes_left', { n: s.notes.left }) : nothing}
        ${s.actions?.left ? t('offline.actions_left', { n: s.actions.left }) : nothing}
        ${s.full ? t('offline.full', { n: s.full }) : nothing}</p>` : nothing}
      ${i.queue.length ? html`
        <p><strong>${t(i.queue.length === 1 ? 'offline.waiting_one' : 'offline.waiting', { n: i.queue.length })}</strong></p>
        ${i.queue.map((q) => html`
          <div class="row queued">
            <span class="row-main"><span class="title">${q.title || t('offline.untitled')}</span>
              <span class="meta"><span class="chip unsent">${t('offline.kind.' + q.kind)}</span>
                ${q.files ? html`<span class="chip">${t('offline.files', { n: q.files })}</span>` : nothing}
                ${q.failed ? html`<span class="chip refused">${t('offline.refused_chip', { reason: t(q.failed) })}</span>` : nothing}</span></span>
            <span class="row-actions"><button @click=${() => store.dropQueued(q.n).then(() => this.reload())}>${t('action.remove')}</button></span>
          </div>`)}` : nothing}
      <p class="buttons">
        ${i.queue.length ? html`<button @click=${() => store.sendNow().then(() => this.reload())}>${t('offline.send_now')}</button>` : nothing}
        <button ?disabled=${this.busy} @click=${() => this.refresh()}>${t(this.busy ? 'offline.refreshing' : 'offline.refresh')}</button>
        <button class=${this.sure ? 'danger' : ''} @click=${() => this.remove()}>
          ${this.sure ? t(i.queue.length ? 'offline.remove_sure_unsent' : 'offline.remove_sure', { n: i.queue.length }) : t('offline.remove')}</button>
      </p>`;
  }
}
customElements.define('gtd-offline', Offline);
