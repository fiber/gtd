// The day's appointments, read from the calendars the user subscribed to
// (Settings › Calendars). gtd shows them and manages none: nothing here can
// be created, changed or opened in a calendar. Which appointment falls into
// which day, their order and whom a title names are decided by the server.
import { store } from './store.js';
import { t, fmtAgo, fmtClock } from './i18n.js';
import { View, html, nothing, toast, privacy } from './widgets.js';

// The browser's time zone and day: appointments are read where the user is.
const zone = () => {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ''; } catch { return ''; }
};

// span is an appointment's start and end as clock times, for tomorrow's
// line. One that runs into the day after ends in "…".
function span(e) {
  const start = new Date(e.start);
  const end = new Date(e.end);
  const next = new Date(start.getFullYear(), start.getMonth(), start.getDate() + 1);
  return `${fmtClock(e.start)} – ${end > next ? '…' : fmtClock(e.end)}`;
}

// <gtd-day>: the appointments of today, and tomorrow's in one line. It is
// not there at all for someone without a calendar.
class Day extends View {
  static properties = { data: { state: true }, hidden_: { state: true } };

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
    try {
      this.data = await store.day({ tz: zone() });
    } catch { /* the day's lists do not depend on the calendar */ }
  }

  // when says how long an appointment takes of this day: its times, "all
  // day", or an open end where it began before or runs on after.
  when(e, d) {
    if (e.all_day) return t('day.all_day');
    const from = new Date(e.start) < new Date(d.from) ? '…' : fmtClock(e.start);
    const to = new Date(e.end) > new Date(d.to) ? '…' : fmtClock(e.end);
    return e.start === e.end ? from : `${from} – ${to}`;
  }

  entry(e, d) {
    const now = Date.now();
    const state = e.all_day ? '' : new Date(e.end) <= now ? 'past' : new Date(e.start) <= now ? 'now' : '';
    return html`
      <li class=${state}>
        <span class="when">${this.when(e, d)}</span>
        <span class="what">${this.hidden_ ? html`<span class="veiled">${t('day.private')}</span>` : html`
          <span class="title">${e.title || t('day.untitled')}</span>
          ${e.location ? html`<span class="place">${e.location}</span>` : nothing}
          ${e.person ? html`<a class="chip link" href=${'people/' + encodeURIComponent(e.person)} title=${t('people.open', { name: e.person })}>${e.person}</a>` : nothing}`}
          ${e.free ? html`<span class="chip">${t('day.free')}</span>` : nothing}
        </span>
        <span class="chip calendar">${e.calendar}</span>
      </li>`;
  }

  render() {
    const d = this.data;
    if (!d || !d.feeds) return nothing;
    return html`
      <section class="day">
        <h2>${t('day.title')}</h2>
        ${d.events.length ? html`<ul>${d.events.map((e) => this.entry(e, d))}</ul>` : html`<p class="none">${t('day.none')}</p>`}
        ${d.tomorrow.length ? html`<p class="tomorrow"><label>${t('day.tomorrow')}</label>
          ${this.hidden_ ? t('day.tomorrow_count', { n: d.tomorrow.length })
            : d.tomorrow.map((e) => `${e.all_day ? '' : span(e) + ' '}${e.title || t('day.untitled')}`).join(' · ')}</p>` : nothing}
        ${d.stale ? html`<p class="stale">${t('day.stale')}</p>` : nothing}
      </section>`;
  }
}
customElements.define('gtd-day', Day);

// <gtd-calendars>: the user's calendar feeds, in Settings. A feed's address
// is like a password: it is sent once and never shown again.
class Calendars extends View {
  static properties = { feeds: { state: true }, busy: { state: true } };

  async reload() {
    const res = await this.run(() => store.calendars());
    if (res) this.feeds = res.feeds;
  }

  async add(e) {
    e.preventDefault();
    const f = e.target;
    this.busy = true;
    const res = await this.run(() => store.addCalendar(f.name.value, f.url.value));
    this.busy = false;
    if (!res) return;
    this.feeds = res.feeds;
    f.reset();
    const made = res.feeds[res.feeds.length - 1];
    toast(made.error ? t('calendar.added_failing') : t('calendar.added', { n: made.events }), !!made.error);
  }

  async again(f) {
    this.busy = true;
    const res = await this.run(() => store.refreshCalendar(f.id));
    this.busy = false;
    if (res) this.feeds = res.feeds;
  }

  async remove(f) {
    const res = await this.run(() => store.removeCalendar(f.id));
    if (res) this.feeds = res.feeds;
  }

  render() {
    const feeds = this.feeds || [];
    return html`
      <h2>${t('calendar.title')}</h2>
      <p><small>${t('calendar.about')}</small></p>
      ${feeds.map((f) => html`
        <div class="row calendar-feed"><span class="row-main"><span class="title">${f.name}</span>
          <span class="meta"><span class="chip">${f.host}</span>
            <small>${f.fetched ? t('calendar.status', { n: f.events, ago: fmtAgo(f.fetched) }) : t('calendar.never')}</small>
            ${f.error ? html`<small class="error">${t('calendar.err.' + f.error)}</small>` : nothing}
            ${f.unknown ? html`<small>${t(f.unknown === 1 ? 'calendar.unknown_one' : 'calendar.unknown', { n: f.unknown })}</small>` : nothing}
            ${f.zones ? html`<small>${t(f.zones === 1 ? 'calendar.zones_one' : 'calendar.zones', { n: f.zones })}</small>` : nothing}</span></span>
          <span class="row-actions"><button ?disabled=${this.busy} @click=${() => this.again(f)}>${t('calendar.again')}</button>
            <button @click=${() => this.remove(f)}>${t('action.remove')}</button></span></div>`)}
      <form class="password" @submit=${(e) => this.add(e)}>
        <div class="field"><label>${t('calendar.name')}</label>
          <input type="text" name="name" required maxlength="40" placeholder=${t('calendar.name_example')}></div>
        <div class="field"><label>${t('calendar.address')}</label>
          <input type="text" name="url" required maxlength="2000" autocomplete="off" autocapitalize="off" spellcheck="false">
          <small>${t('calendar.address_hint')}</small></div>
        <button type="submit" ?disabled=${this.busy}>${this.busy ? t('calendar.reading') : t('calendar.add')}</button>
      </form>`;
  }
}
customElements.define('gtd-calendars', Calendars);
