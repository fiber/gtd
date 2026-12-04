// Agents: the work programs do for you, in one list, ordered by what it
// asks of you. The server reads the threads and orders; this file shows.
import { store } from './store.js';
import { t, fmtAgo } from './i18n.js';
import { View, html, nothing, meta, shown } from './widgets.js';

class Agents extends View {
  static properties = { data: { state: true } };
  static keep = []; // nothing to restore but the scroll position, which the app keeps

  async reload() {
    this.data = await this.run(() => store.agents());
  }

  row(r) {
    return html`
      <div class="row agent-run" data-id=${r.id} data-status=${r.status} tabindex="0">
        <span class="mark" data-kind=${r.kind} data-state=${r.state}></span>
        <a class="row-main" href=${'i/' + r.id}>
          <span class="title">${shown(r)}</span>
          ${r.line ? html`<span class="line">${r.line}</span>` : nothing}
          <span class="meta"><span class="chip agent">${r.agent}</span>
            ${r.open_decisions ? html`<span class="chip waiting">${t('decisions.open', { n: r.open_decisions })}</span>` : nothing}
            ${r.needs_open ? html`<span class="chip waiting">${t('needs.open', { n: r.needs_open, of: r.needs })}</span>` : nothing}
            <span class="chip">${fmtAgo(r.at || r.since)}</span>${meta(r, { state: true })}</span>
        </a>
      </div>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const groups = ['needs_you', 'failed', 'done', 'blocked', 'working'].map((s) => [s, d.runs.filter((r) => r.status === s)]);
    return html`
      ${this.hasAttribute('embedded') ? nothing : html`<header class="bar"><h1>${t('nav.agents')}</h1></header>`}
      ${d.runs.length ? nothing : html`<p class="empty">${t('agents.empty')}</p><p class="notice">${t('agents.how')}</p>`}
      ${(d.assistants || []).length ? html`
        <h2 class="agent-group">${t('agents.yours')} <span class="count">${d.assistants.length}</span></h2>
        ${d.assistants.map((a) => html`
          <div class="row"><span class="row-main"><span class="title">${a.name}</span>
            <span class="meta"><span class="chip">${t(a.runner ? 'agents.kind_runner' : 'agents.kind_token')}</span>
              ${a.area_title ? html`<span class="chip context">${a.area_title}</span>` : nothing}
              ${a.runner ? nothing : html`<span class="chip">${a.last_used ? t('agents.seen', { ago: fmtAgo(a.last_used) }) : t('agents.never_seen')}</span>`}
              ${a.waiting ? html`<a class="chip waiting" href=${'people/' + encodeURIComponent(a.name)}>${t('agents.waiting_for', { n: a.waiting })}</a>` : nothing}</span></span></div>`)}
        <p><small>${t('agents.yours_hint')}</small></p>` : nothing}
      ${groups.filter(([, list]) => list.length).map(([status, list]) => html`
        <h2 class="agent-group s-${status}">${t('agents.group.' + status)} <span class="count">${list.length}</span></h2>
        ${list.map((r) => this.row(r))}`)}`;
  }
}
customElements.define('gtd-agents', Agents);
