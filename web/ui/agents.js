// Agents: the work programs do for you, in one list, ordered by what it
// asks of you. The server reads the threads and orders; this file shows.
import { store } from './store.js';
import { t, fmtAgo } from './i18n.js';
import { View, html, nothing, meta, shown, toast } from './widgets.js';

class Agents extends View {
  static properties = { data: { state: true }, sure: { state: true }, busy: { state: true } };
  static keep = []; // nothing to restore but the scroll position, which the app keeps

  async reload() {
    this.data = await this.run(() => store.agents());
  }

  // A nudge is a line of the user in the task's thread: an agent that
  // listens gets it like any answer, and says where the task stands.
  canNudge(r) { return ['working', 'blocked', 'queued'].includes(r.status); }

  async nudge(list) {
    this.busy = true;
    let n = 0;
    for (const r of list) {
      if (await this.run(async () => { await store.comment({ id: r.id, space: r.space }, t('agents.nudge_text')); return true; })) n++;
    }
    this.busy = false;
    this.sure = '';
    if (n) toast(t('agents.nudged', { n }));
    this.reload();
  }

  // Nudging a whole group asks once more: it writes into every thread.
  nudgeAll(status, list) {
    if (this.sure !== status) {
      this.sure = status;
      clearTimeout(this.sureTimer);
      this.sureTimer = setTimeout(() => { this.sure = ''; }, 5000);
      return;
    }
    this.nudge(list);
  }

  // What an agent reported done is the user's to close: here, without
  // opening each. Only an action can be done; a capture is clarified first.
  canClose(r) { return r.status === 'done' && r.kind === 'action'; }

  async close(list) {
    this.busy = true;
    let n = 0;
    for (const r of list) {
      if (await this.run(async () => { await store.transition(r, 'done'); return true; })) n++;
    }
    this.busy = false;
    this.sure = '';
    if (n) toast(t('agents.closed', { n }));
    this.reload();
  }

  closeAll(list) {
    if (this.sure !== 'close') {
      this.sure = 'close';
      clearTimeout(this.sureTimer);
      this.sureTimer = setTimeout(() => { this.sure = ''; }, 5000);
      return;
    }
    this.close(list);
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
        ${this.canClose(r) ? html`<span class="row-actions"><button ?disabled=${this.busy} title=${t('agents.close_hint')} @click=${() => this.close([r])}>${t('transition.done')}</button></span>` : nothing}
        ${this.canNudge(r) ? html`<span class="row-actions"><button ?disabled=${this.busy} title=${t('agents.nudge_hint')} @click=${() => this.nudge([r])}>${t('agents.nudge')}</button></span>` : nothing}
      </div>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const groups = ['needs_you', 'failed', 'done', 'blocked', 'working', 'queued'].map((s) => [s, d.runs.filter((r) => r.status === s)]);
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
        <h2 class="agent-group s-${status}">${t('agents.group.' + status)} <span class="count">${list.length}</span>
          ${list.length > 1 && this.canNudge(list[0]) ? html`<button class="link" ?disabled=${this.busy} title=${t('agents.nudge_hint')}
            @click=${() => this.nudgeAll(status, list)}>${this.sure === status ? t('agents.nudge_all_sure', { n: list.length }) : t('agents.nudge_all')}</button>` : nothing}
          ${list.filter((r) => this.canClose(r)).length > 1 ? html`<button class="link" ?disabled=${this.busy} title=${t('agents.close_hint')}
            @click=${() => this.closeAll(list.filter((r) => this.canClose(r)))}>${this.sure === 'close' ? t('agents.close_all_sure', { n: list.filter((r) => this.canClose(r)).length }) : t('agents.close_all')}</button>` : nothing}</h2>
        ${list.map((r) => this.row(r))}`)}`;
  }
}
customElements.define('gtd-agents', Agents);
