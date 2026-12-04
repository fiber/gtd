// Inbox: captures (oldest first) and "From others" (SPEC §5.1).
import { store } from './store.js';
import { t, fmtTime } from './i18n.js';
import { View, html, nothing, row, toast, who, go } from './widgets.js';

class Inbox extends View {
  static properties = { data: { state: true } };

  // While the model reads the inbox (the server says so, whoever pressed
  // and on whichever device), the page looks again every few seconds: the
  // rows get their mark as answers arrive.
  async reload() {
    this.data = await this.run(() => store.inbox());
    this.watch();
  }

  watch() {
    clearTimeout(this._poll);
    if (this.data?.reading && this.isConnected) this._poll = setTimeout(() => this.reload(), 2500);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    clearTimeout(this._poll);
  }

  // The note the user keeps on this page (a routine). Its check boxes can be
  // ticked for the day: that is remembered in this browser only and starts
  // empty the next day. Nothing about the note changes.
  updated() {
    this.querySelectorAll('.inbox-note').forEach((sec) => {
      const box = sec.querySelector('.body');
      const id = sec.dataset.note;
      // The user's own note keeps the key it always had; a shared one has its own.
      const key = sec.dataset.shared ? ['gtd.inbox.ticks', id].join('.') : 'gtd.inbox.ticks';
      let ticks = {};
      try { ticks = JSON.parse(localStorage.getItem(key) || '{}'); } catch { /* private browsing */ }
      if (ticks.day !== this.data.today || ticks.note !== id) ticks = { day: this.data.today, note: id, on: [] };
      box.querySelectorAll('input[type=checkbox]').forEach((el, i) => {
        el.disabled = false;
        el.checked = ticks.on.includes(i);
        el.onchange = () => {
          ticks.on = ticks.on.filter((x) => x !== i).concat(el.checked ? [i] : []);
          try { localStorage.setItem(key, JSON.stringify(ticks)); } catch { /* private browsing */ }
        };
      });
    });
  }

  // AI, on request: the model reads the captures that have no proposals
  // yet. The page stays usable meanwhile. Nothing is clarified: each panel
  // in Clarify then opens with proposals.
  async suggestAll() {
    if (this.data.reading) return;
    this.data = { ...this.data, reading: true };
    this.watch();
    const res = await this.run(() => store.suggestInbox());
    // The inbox page on screen by now (this one, or a later one) shows the result.
    document.querySelector('gtd-inbox')?.reload();
    if (!res) return;
    const said = [t(res.done ? 'inbox.suggested' : 'inbox.suggested_none', { n: res.done })];
    if (res.skipped) said.push(t('inbox.suggest_skipped', { n: res.skipped }));
    if (res.failed) said.push(t('inbox.suggest_failed', { n: res.failed }));
    if (res.left) said.push(t('inbox.suggest_left', { n: res.left }));
    toast(said.join(' '));
  }

  // What an agent asks and that takes longer than a moment becomes an
  // action of the user's own, and leaves From others.
  async followUp(n) {
    const res = await this.run(() => store.followUp(n.item));
    if (!res) return;
    toast(t('followup.made'), false, { label: t('followup.open'), run: () => go('/i/' + res.id) });
    this.reload();
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const ready = d.proposed || [];
    const spark = html`<span class="chip spark" title=${t('inbox.proposed_hint')}>✦</span>`;
    return html`
      <header class="bar">
        <h1>${t('nav.inbox')}</h1>
        <span class="buttons">
          ${store.me.ai?.on && (d.unasked || d.reading) ? html`<button ?disabled=${d.reading}
            title=${t('inbox.suggest_hint', { model: store.me.ai.name })} @click=${() => this.suggestAll()}>
            ${d.reading ? t('inbox.suggesting', { n: ready.length, total: d.captures.length }) : '✦ ' + t('inbox.suggest_all', { n: d.unasked })}</button>` : nothing}
          ${d.captures.length ? html`<a class="button primary" href="clarify">${t('inbox.process', { n: d.captures.length })}</a>` : nothing}
        </span>
      </header>
      ${d.note ? html`<section class="inbox-note" data-note=${d.note.id}>
        <a class="title" href=${'i/' + d.note.id}>${d.note.title}</a>
        <div class="body" .innerHTML=${d.note.body_html}></div>
      </section>` : nothing}
      ${(d.shared_notes || []).map((n) => html`<section class="inbox-note" data-note=${n.id} data-shared="1">
        <a class="title" href=${'i/' + n.id}>${n.title}</a> <small>${t('inbox.note_from', { space: n.space_name })}</small>
        <div class="body" .innerHTML=${n.body_html}></div>
      </section>`)}
      <h2>${t('inbox.captures')}</h2>
      ${d.captures.length ? d.captures.map((c) => row(c, { actions: ready.includes(c.id) ? spark : null })) : html`<p class="empty">${t('inbox.zero')}</p>`}
      <h2>${t('inbox.from_others')}</h2>
      ${d.notifications.length ? d.notifications.map((n) => html`
        <div class="row">
          <a class="row-main" href=${'i/' + n.item}>
            <span class="title">${n.title}</span>
            <span class="meta">${n.n > 1 ? html`<span class="chip count" title=${t('inbox.notices', { n: n.n })}>${n.n}</span>` : nothing}<span class="chip unblocked">${t('notification.' + n.type)}</span>
              ${n.from ? html`<span class="chip">${who(n.from)}</span>` : nothing}<span class="chip">${fmtTime(n.ts)}</span></span>
          </a>
          <span class="row-actions">${n.holds ? html`<button title=${t('followup.hint')} @click=${() => this.followUp(n)}>${t('followup.make')}</button>` : html`<button @click=${() => this.run(async () => { for (const seq of n.seqs || [n.seq]) await store.dismiss(seq); })}>${t('action.dismiss')}</button>`}</span>
        </div>`) : html`<p class="empty">${t('inbox.nothing_from_others')}</p>`}
      ${(d.shared || []).length ? html`<h2>${t('share.list')}</h2>
        ${d.shared.map((x) => html`
          <div class="row">
            <span class="mark" data-kind=${x.kind} data-state=${x.state}></span>
            <a class="row-main" href=${'i/' + x.id}><span class="title">${x.title}</span>
              <span class="meta"><span class="chip">${who('@' + x.by)}</span><span class="chip">${fmtTime(x.updated)}</span></span></a>
          </div>`)}` : nothing}`;
  }
}
customElements.define('gtd-inbox', Inbox);
