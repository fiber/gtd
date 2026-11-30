// Done: the retrospective. What was finished in a period, by project, with
// filters. The server reads it from the log of changes, so the day is the
// day a thing was finished.
import { store } from './store.js';
import { t, fmtDate } from './i18n.js';
import { View, html, nothing, select, toast } from './widgets.js';

const PERIODS = [7, 14, 30, 90];

class Done extends View {
  static keep = ['days', 'from', 'to', 'space', 'area', 'project', 'who', 'dropped'];
  static properties = {
    data: { state: true }, days: { state: true }, from: { state: true }, to: { state: true },
    space: { state: true }, area: { state: true }, project: { state: true }, who: { state: true }, dropped: { state: true },
  };

  constructor() {
    super();
    this.days = 14;
    this.from = this.to = this.space = this.area = this.project = this.who = '';
    this.dropped = false;
  }

  async reload() {
    const range = this.from && this.to ? { from: this.from, to: this.to } : { days: this.days };
    const res = await this.run(() => store.done({ ...range, space: this.space, area: this.area, project: this.project, who: this.who, dropped: this.dropped ? '1' : '' }));
    if (res) this.data = res;
  }

  set(key, value) {
    this[key] = value;
    if (key === 'days') this.from = this.to = '';
    this.reload();
  }

  // Two dates replace the number of days once both are set.
  range(key, value) {
    this[key] = value;
    if (this.from && this.to) this.reload();
  }

  day(iso) {
    return new Intl.DateTimeFormat(document.documentElement.lang || undefined, { weekday: 'short', day: 'numeric', month: 'short' }).format(new Date(iso));
  }

  // The list as plain text, for a status report.
  async copy() {
    const d = this.data;
    const lines = [t('done.report', { from: fmtDate(d.from), to: fmtDate(d.to) }), ''];
    for (const g of d.groups) {
      lines.push((g.id ? g.title : t('done.no_project')) + (g.finished ? ' (' + t(g.finished.state === 'dropped' ? 'state.dropped' : 'done.project_finished') + ')' : ''));
      for (const it of g.items) lines.push('- ' + it.title + (it.state === 'dropped' ? ' (' + t('state.dropped') + ')' : ''));
      lines.push('');
    }
    try {
      await navigator.clipboard.writeText(lines.join('\n').trim() + '\n');
      toast(t('done.copied'));
    } catch {
      toast(t('done.copy_failed'), true);
    }
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const o = d.options;
    const max = Math.max(1, ...d.weeks.map((w) => w.n));
    const total = d.done + d.dropped;
    return html`
      <header class="bar">
        <h1>${t('done.title')}</h1>
        <button ?disabled=${!total} @click=${() => this.copy()}>${t('done.copy')}</button>
      </header>
      <div class="filters done-filters">
        <div class="tabs">${PERIODS.map((n) => html`
          <button class=${!this.from && this.days === n ? 'on' : ''} @click=${() => this.set('days', n)}>${t('done.days', { n })}</button>`)}</div>
        <label class="range">${t('done.from')} <input type="date" .value=${this.from} max=${store.me.today} @change=${(e) => this.range('from', e.target.value)}></label>
        <label class="range">${t('done.to')} <input type="date" .value=${this.to} max=${store.me.today} @change=${(e) => this.range('to', e.target.value)}></label>
      </div>
      <div class="filters done-filters">
        ${o.spaces.length > 1 ? select(o.spaces, this.space, (v) => this.set('space', v), t('done.all_spaces')) : nothing}
        ${o.areas.length ? select([...o.areas, { id: 'none', title: t('done.no_area') }], this.area, (v) => this.set('area', v), t('board.all_areas')) : nothing}
        ${select(o.projects, this.project, (v) => this.set('project', v), t('board.all_projects'))}
        ${o.who.length > 1 || this.who ? select([...new Set([...o.who, this.who].filter(Boolean))].map((w) => ({ id: w, title: w })), this.who, (v) => this.set('who', v), t('done.anyone')) : nothing}
        <label class="check"><input type="checkbox" .checked=${this.dropped} @change=${(e) => this.set('dropped', e.target.checked)}> <span>${t('done.with_dropped')}</span></label>
      </div>
      <p class="done-sum">${t('done.summary', { n: d.done, from: fmtDate(d.from), to: fmtDate(d.to) })}${d.dropped ? ' ' + t('done.summary_dropped', { n: d.dropped }) : ''}</p>
      ${d.weeks.length > 1 ? html`<div class="done-weeks">${d.weeks.map((w) => html`
        <div class="week" title=${t('done.week_of', { date: fmtDate(w.start) })}>
          <span class="n">${w.n}</span><span class="bar" style=${'height:' + Math.round(4 + 44 * w.n / max) + 'px'}></span>
          <span class="start">${this.day(w.start + 'T12:00:00')}</span></div>`)}</div>` : nothing}
      ${d.groups.map((g) => html`
        <section class="done-group">
          <h2>${g.id ? html`<a href=${'p/' + g.id}>${g.title}</a>` : t('done.no_project')}
            ${g.finished ? html`<span class="chip state s-${g.finished.state}">${t(g.finished.state === 'dropped' ? 'state.dropped' : 'done.project_finished')} · ${this.day(g.finished.at)}</span>` : nothing}
            ${g.items.length ? html`<span class="n">${g.items.length}</span>` : nothing}</h2>
          ${g.items.map((it) => html`
            <a class="done-row is-${it.state}" href=${'i/' + it.id}>
              <span class="title">${it.title}</span>
              <span class="meta">${it.state === 'dropped' ? html`<span class="chip state s-dropped">${t('state.dropped')}</span>` : nothing}
                ${it.by !== store.me.user.id ? html`<span class="chip">${it.by}</span>` : nothing}
                <small>${this.day(it.at)}</small></span></a>`)}
        </section>`)}
      ${total ? nothing : html`<p class="empty">${t('done.empty')}</p>`}`;
  }
}
customElements.define('gtd-done', Done);
