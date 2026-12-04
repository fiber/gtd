// Notices on this device (Settings). The browser asks the user, gets an
// address at its push service, and gtd's server is told that address. What
// is sent and when is the server's business (web/push.go).
import { store } from './store.js';
import { t } from './i18n.js';
import { View, html, nothing, toast } from './widgets.js';

const can = () => 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
const bytes = (b64) => Uint8Array.from(atob(b64.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));

class Push extends View {
  static properties = { status: { state: true }, mine: { state: true }, note: { state: true }, busy: { state: true } };

  async reload() {
    this.status = await this.run(() => store.push());
    this.mine = can() ? await this.subscription() : null;
  }

  // The page's service worker, if it has one: without it (a page that was
  // not installed yet, or a browser that refuses) there is no one to take a
  // notice. Waiting for "ready" would never end there.
  async worker() {
    try { return await navigator.serviceWorker.getRegistration() || null; } catch { return null; }
  }

  async subscription() {
    try {
      const reg = await this.worker();
      return reg ? await reg.pushManager.getSubscription() : null;
    } catch { return null; }
  }

  async enable() {
    this.busy = true;
    this.note = '';
    try {
      if (await Notification.requestPermission() !== 'granted') { this.note = t('push.denied'); return; }
      const reg = await this.worker();
      if (!reg) { this.note = t('push.unsupported'); return; }
      const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(this.status.key) });
      await store.pushOn(sub.toJSON());
      toast(t('push.on'));
    } catch (e) {
      this.note = t('push.failed', { why: e.message || String(e) });
    } finally {
      this.busy = false;
      await this.reload();
    }
  }

  async disable() {
    this.busy = true;
    try {
      const sub = await this.subscription();
      if (sub) {
        await store.pushOff(sub.endpoint);
        await sub.unsubscribe();
      }
      toast(t('push.off'));
    } catch (e) {
      this.note = t('push.failed', { why: e.message || String(e) });
    } finally {
      this.busy = false;
      await this.reload();
    }
  }

  async test() {
    const r = await this.run(() => store.pushTest());
    if (r) this.note = r.failed ? t('push.sent_failed', { n: r.sent, m: r.failed }) : t('push.sent', { n: r.sent });
  }

  render() {
    const s = this.status;
    if (!s) return nothing;
    return html`
      <section class="push">
        <h2>${t('push.title')}</h2>
        <p class="hint">${t('push.about')}</p>
        ${!s.key ? html`<p class="notice">${t('push.unavailable')}</p>` : !can() ? html`<p class="notice">${t('push.unsupported')}</p>` : html`
          <p>
            ${this.mine
              ? html`<button ?disabled=${this.busy} @click=${() => this.disable()}>${t('push.disable')}</button>
                     <button ?disabled=${this.busy} @click=${() => this.test()}>${t('push.test')}</button>`
              : html`<button class="primary" ?disabled=${this.busy} @click=${() => this.enable()}>${t('push.enable')}</button>`}
          </p>`}
        ${s.devices ? html`<p class="hint">${t('push.devices', { n: s.devices })}</p>` : nothing}
        ${this.note ? html`<p class="notice">${this.note}</p>` : nothing}
      </section>`;
  }
}
customElements.define('gtd-push', Push);
