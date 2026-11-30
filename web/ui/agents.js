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
            <span class="chip">${fmtAgo(r.at || r.since)}</span>${meta(r, { state: true })}</span>
        </a>
      </div>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const groups = ['needs_you', 'failed', 'done', 'working'].map((s) => [s, d.runs.filter((r) => r.status === s)]);
    return html`
      <header class="bar"><h1>${t('nav.agents')}</h1></header>
      ${d.runs.length ? nothing : html`<p class="empty">${t('agents.empty')}</p><p class="notice">${t('agents.how')}</p>`}
      ${groups.filter(([, list]) => list.length).map(([status, list]) => html`
        <h2 class="agent-group s-${status}">${t('agents.group.' + status)} <span class="count">${list.length}</span></h2>
        ${list.map((r) => this.row(r))}`)}`;
  }
}
customElements.define('gtd-agents', Agents);
