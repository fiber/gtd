// The briefing before a weekly review: what has not moved for a while, and
// why it is listed. The server makes the list; it needs no AI. On request a
// model adds one proposed decision per entry (marked ✦). Nothing here decides
// anything: every entry opens its item, and the review asks about it as usual.
import { store } from './store.js';
import { t } from './i18n.js';
import { View, html, nothing, row, toast } from './widgets.js';

const REASONS = ['waiting', 'stuck', 'stale', 'someday'];

class ReviewPrep extends View {
  // Coming back from an entry, the list is as it was, proposals included.
  static keep = ['open', 'data'];
  static properties = { data: { state: true }, open: { state: true }, asking: { state: true } };

  async reload() {
    const fresh = await this.run(() => store.reviewPrep(false));
    if (!fresh) return;
    // What was proposed stays with its entry while the entry is on the list.
    const old = Object.fromEntries((this.data?.entries || []).map((e) => [e.id, e]));
    for (const e of fresh.entries) {
      if (old[e.id]?.decision) Object.assign(e, { decision: old[e.id].decision, text: old[e.id].text });
    }
    this.data = fresh;
  }

  async propose() {
    this.asking = true;
    const res = await this.run(() => store.reviewPrep(true));
    this.asking = false;
    if (!res) return;
    this.data = res;
    toast(t(res.proposed ? 'prep.proposed' : 'prep.proposed_none', { n: res.proposed })
      + (res.skipped ? ' ' + t('prep.skipped', { n: res.skipped }) : ''));
  }

  entry(e) {
    return row(e, {
      actions: html`
        ${e.decision ? html`<span class="chip proposal" title=${t('prep.proposal_hint')}>✦ ${t('prep.decision.' + e.decision)}${e.text ? html` · ${e.text}` : nothing}</span>` : nothing}
        ${e.days > 0 ? html`<span class="chip days">${t(e.days === 1 ? 'prep.day' : 'prep.days', { n: e.days })}</span>` : nothing}`,
    });
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const coach = store.me.user.coach;
    const inbox = d.inbox_old ? html`<p class="notice inbox-old"><span>${t(d.inbox_old === 1 ? 'prep.inbox_old_one' : 'prep.inbox_old', { n: d.inbox_old })}${coach ? ' ' + t('prep.why.inbox') : ''}</span>
      <a class="button" href="clarify">${t('inbox.clarify')}</a></p>` : nothing;
    if (!d.entries.length) return inbox;
    const total = Object.values(d.totals).reduce((a, b) => a + b, 0);
    return html`${inbox}
      <details class="prep" ?open=${!!this.open} @toggle=${(e) => { this.open = e.target.open; }}>
        <summary>${t(total === 1 ? 'prep.title_one' : 'prep.title', { n: total })}</summary>
        <div class="prep-head">
          <small>${t('prep.about')}</small>
          ${store.me.ai?.on ? html`<button ?disabled=${this.asking} title=${t('prep.propose_hint', { model: store.me.ai.name })}
            @click=${() => this.propose()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('prep.propose')}</button>` : nothing}
        </div>
        ${REASONS.filter((r) => d.totals[r]).map((r) => {
          const list = d.entries.filter((e) => e.reason === r);
          return html`
            <h3>${t('prep.reason.' + r)}${d.totals[r] > list.length ? html` <small>${t('prep.more', { n: d.totals[r] - list.length })}</small>` : nothing}</h3>
            ${coach ? html`<p class="why">${t('prep.why.' + r)}</p>` : nothing}
            ${list.map((e) => this.entry(e))}`;
        })}
      </details>`;
  }
}
customElements.define('gtd-review-prep', ReviewPrep);
