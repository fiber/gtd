// Calendar: this week and the next at a glance. It shows what is fixed: the
// appointments of the calendars the user subscribed to (Settings ›
// Calendars) and the due and target dates of their own actions and
// projects. It is for looking: nothing here can be created, moved or
// changed. Which day holds what is decided by the server.
import { store } from './store.js';
import { t, fmtClock } from './i18n.js';
import { View, html, nothing, privacy } from './widgets.js';
import { whoChips, editButton } from './appoint.js';

const zone = () => {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ''; } catch { return ''; }
};
const dateOf = (ymd) => { const [y, m, d] = ymd.split('-').map(Number); return new Date(y, m - 1, d); };
const fmt = (ymd, opts) => new Intl.DateTimeFormat(store.me.lang, opts).format(dateOf(ymd));

class Calendar extends View {
  static properties = { data: { state: true }, hidden_: { state: true }, editing: { state: true } };

  connectedCallback() {
    super.connectedCallback();
    this.hidden_ = privacy.on;
    this._privacy = (e) => { this.hidden_ = e.detail; };
    window.addEventListener('gtd-privacy', this._privacy);
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener('gtd-privacy', this._privacy);
  }

  async reload() {
    this.data = await this.run(() => store.weeks({ tz: zone() }));
  }

  // when: an appointment's times within its day; an open end where it began
  // before the day or runs on after it.
  when(e, day) {
    if (e.all_day) return t('day.all_day');
    const start = dateOf(day.date);
    const end = new Date(start.getFullYear(), start.getMonth(), start.getDate() + 1);
    const from = new Date(e.start) < start ? '…' : fmtClock(e.start);
    const to = new Date(e.end) > end ? '…' : fmtClock(e.end);
    return e.start === e.end ? from : `${from} – ${to}`;
  }

  event(e, day) {
    if (e.birthday) {
      return html`
        <li class="allday birthday">
          <span class="when">${t('day.birthday')}</span>
          ${this.hidden_ ? html`<span class="veiled">${t('day.birthday_private')}</span>` : html`
            <a class="title" href=${'people/' + encodeURIComponent(e.person)}>${e.title}</a>${e.age ? html` <small>${t('day.turns', { n: e.age })}</small>` : nothing}`}
        </li>`;
    }
    if (e.eve) {
      return html`
        <li class="eve" title=${this.hidden_ ? '' : e.calendar}>
          <span class="when">${t('day.eve')}</span>
          ${this.hidden_ ? html`<span class="veiled">${t('day.private')}</span>` : html`
            <span class="title">${e.title || t('day.untitled')}</span>
            <span class="cal">${t('day.eve_for', { when: e.all_day ? t('day.all_day') : fmtClock(e.start) })}</span>`}
        </li>`;
    }
    const now = Date.now();
    const state = e.all_day ? 'allday' : new Date(e.end) <= now ? 'past' : new Date(e.start) <= now ? 'now' : '';
    return html`
      <li class="${state} ${e.free ? 'free' : ''}" title=${this.hidden_ ? '' : [e.title, e.location, e.calendar, e.info ? t('day.info') : ''].filter(Boolean).join(' · ')}>
        <span class="when">${this.when(e, day)}</span>
        ${this.hidden_ ? html`<span class="veiled">${t('day.private')}</span>` : html`
          <span class="title">${e.title || t('day.untitled')}</span>
          <span class="chips-line">${whoChips(e)}
            ${e.join ? html`<a class="chip link join" href=${e.join} target="_blank" rel="noopener">${t('day.join')}</a>` : nothing}</span>`}
        <span class="cal">${e.calendar}${this.hidden_ ? nothing : editButton(e, (x) => { this.editing = x; })}</span>
      </li>`;
  }

  dated(list, key) {
    return list.map((b) => html`
      <a class="dated ${key}" href=${'i/' + b.id}><span class="chip ${key}">${key === 'due' ? t('calendar.due') : t('calendar.target')}</span>
        ${this.hidden_ ? t('calendar.private_item') : b.title}</a>`);
  }

  day(d, today) {
    const cls = d.date === today ? 'today' : d.date < today ? 'gone' : '';
    const empty = !d.events.length && !d.due.length && !d.target.length;
    return html`
      <div class="cal-day ${cls} ${empty ? 'empty' : ''}">
        <h3><span class="wd">${fmt(d.date, { weekday: 'short' })}</span> <span class="dm">${fmt(d.date, { day: 'numeric', month: 'short' })}</span></h3>
        ${d.events.length ? html`<ul>${d.events.map((e) => this.event(e, d))}</ul>` : nothing}
        ${this.dated(d.due, 'due')}${this.dated(d.target, 'target')}
      </div>`;
  }

  render() {
    const d = this.data;
    if (!d) return html`<header class="bar"><h1>${t('nav.calendar')}</h1></header>`;
    const weeks = [d.days.slice(0, 7), d.days.slice(7, 14)];
    return html`
      <header class="bar"><h1>${t('nav.calendar')}</h1></header>
      ${d.feeds ? nothing : html`<p class="notice">${t('calendar.no_feeds')} <a href="settings">${t('nav.settings')}</a></p>`}
      ${d.stale ? html`<p class="notice">${t('day.stale')}</p>` : nothing}
      ${weeks.map((w, i) => html`
        <section class="cal-week">
          <h2>${t(i ? 'calendar.next_week' : 'calendar.this_week')}
            <small>${fmt(w[0].date, { day: 'numeric', month: 'short' })} – ${fmt(w[6].date, { day: 'numeric', month: 'short' })}</small></h2>
          <div class="cal-grid">${w.map((day) => this.day(day, d.today))}</div>
        </section>`)}
      <p class="hint">${t('calendar.read_only')}</p>
      ${this.editing ? html`<gtd-appointment .event=${this.editing}
        @close=${(e) => { this.editing = null; if (e.detail) this.reload(); }}></gtd-appointment>` : nothing}`;
  }
}
customElements.define('gtd-calendar', Calendar);
