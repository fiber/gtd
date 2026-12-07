// The day's appointments, read from the calendars the user subscribed to
// (Settings › Calendars). gtd shows them and manages none: nothing here can
// be created, changed or opened in a calendar. Which appointment falls into
// which day, their order and whom a title names are decided by the server.
import { store } from './store.js';
import { t, fmtAgo, fmtClock, fmtDate } from './i18n.js';
import { View, html, nothing, toast, privacy } from './widgets.js';
import { whoChips, editButton } from './appoint.js';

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
    try {
      this.data = await store.day({ tz: zone() });
    } catch { /* the day's lists do not depend on the calendar */ }
  }

  closeEdit(changed) {
    this.editing = null;
    if (changed) this.reload();
  }

  // when says how long an appointment takes of this day: its times, "all
  // day", or an open end where it began before or runs on after.
  when(e, d) {
    if (e.all_day) return t('day.all_day');
    const from = new Date(e.start) < new Date(d.from) ? '…' : fmtClock(e.start);
    const to = new Date(e.end) > new Date(d.to) ? '…' : fmtClock(e.end);
    return e.start === e.end ? from : `${from} – ${to}`;
  }

  // A contact's birthday: whom to congratulate, linked to their page, where
  // the card offers to call or write.
  birthday(e) {
    return html`
      <li class="birthday">
        <span class="when">${t('day.birthday')}</span>
        <span class="what">${this.hidden_ ? html`<span class="veiled">${t('day.birthday_private')}</span>` : html`
          <a class="title" href=${'people/' + encodeURIComponent(e.person)}>${e.title}</a>
          ${e.age ? html`<span class="place">${t('day.turns', { n: e.age })}</span>` : nothing}`}</span>
        <span class="chip calendar">${t('day.birthdays')}</span>
      </li>`;
  }

  // What a calendar marked "the evening before" holds tomorrow: a line for
  // tonight that says when it is.
  eve(e) {
    return html`
      <li class="eve">
        <span class="when">${t('day.eve')}</span>
        <span class="what">${this.hidden_ ? html`<span class="veiled">${t('day.private')}</span>` : html`
          <span class="title">${e.title || t('day.untitled')}</span>
          <span class="place">${t('day.eve_for', { when: e.all_day ? t('day.all_day') : fmtClock(e.start) })}</span>`}</span>
        <span class="tail"><span class="chip calendar">${e.calendar}</span></span>
      </li>`;
  }

  entry(e, d) {
    if (e.birthday) return this.birthday(e);
    if (e.eve) return this.eve(e);
    const now = Date.now();
    const state = e.all_day ? '' : new Date(e.end) <= now ? 'past' : new Date(e.start) <= now ? 'now' : '';
    return html`
      <li class="${state} ${e.free ? 'free' : ''}">
        <span class="when">${this.when(e, d)}</span>
        <span class="what">${this.hidden_ ? html`<span class="veiled">${t('day.private')}</span>` : html`
          <span class="title">${e.title || t('day.untitled')}</span>
          ${e.location ? html`<span class="place">${e.location}</span>` : nothing}
          ${whoChips(e)}
          ${e.join ? html`<a class="chip link join" href=${e.join} target="_blank" rel="noopener">${t('day.join')}</a>` : nothing}
          ${e.prep ? html`<a class="chip link" href=${'i/' + e.prep}>${t('appoint.prep')}</a>` : nothing}
          ${e.notes ? html`<a class="chip link" href=${'i/' + e.notes}>${t('appoint.notes')}</a>` : nothing}`}
          ${e.free ? html`<span class="chip" title=${e.info ? t('appoint.info') : ''}>${t(e.info ? 'day.info' : 'day.free')}</span>` : nothing}
        </span>
        <span class="tail"><span class="chip calendar">${e.calendar}</span>${this.hidden_ ? nothing : editButton(e, (x) => { this.editing = x; })}</span>
      </li>`;
  }

  render() {
    const d = this.data;
    if (!d || (!d.feeds && !d.events.length && !d.tomorrow.length)) return nothing; // no calendar, and nobody's birthday
    return html`
      <section class="day">
        <h2>${t('day.title')}</h2>
        ${d.events.length ? html`<ul>${d.events.map((e) => this.entry(e, d))}</ul>` : html`<p class="none">${t('day.none')}</p>`}
        ${d.tomorrow.length ? html`<p class="tomorrow"><label>${t('day.tomorrow')}</label>
          ${this.hidden_ ? t('day.tomorrow_count', { n: d.tomorrow.length })
            : d.tomorrow.map((e) => (e.birthday ? t('day.birthday_of', { name: e.title })
              : `${e.all_day ? '' : span(e) + ' '}${e.title || t('day.untitled')}`)).join(' · ')}</p>` : nothing}
        ${d.stale ? html`<p class="stale">${t('day.stale')}</p>` : nothing}
        ${this.editing ? html`<gtd-appointment .event=${this.editing} @close=${(e) => this.closeEdit(e.detail)}></gtd-appointment>` : nothing}
      </section>`;
  }
}
customElements.define('gtd-day', Day);

// <gtd-calendars>: the user's calendar feeds, in Settings. A feed's address
// is like a password: it is sent once and never shown again.
class Calendars extends View {
  static properties = { feeds: { state: true }, busy: { state: true }, mine: { state: true }, suggest: { state: true } };

  // take keeps what the server says about the calendars: the list, the
  // addresses that are the user's own, and the one it takes for theirs.
  take(res) {
    this.feeds = res.feeds;
    this.mine = res.mine || [];
    this.suggest = res.suggest || '';
  }

  async reload() {
    const res = await this.run(() => store.calendars());
    if (res) this.take(res);
  }

  async setMine(list) {
    const res = await this.run(() => store.setMyMails(list));
    if (res) this.take(res);
  }

  async add(e) {
    e.preventDefault();
    const f = e.target;
    this.busy = true;
    const res = await this.run(() => store.addCalendar(f.name.value, f.url.value));
    this.busy = false;
    if (!res) return;
    this.take(res);
    f.reset();
    const made = res.feeds[res.feeds.length - 1];
    toast(made.error ? t('calendar.added_failing') : t('calendar.added', { n: made.events }), !!made.error);
  }

  // A calendar that only comes as a file to download (a waste-collection
  // plan): uploaded here, and again when the next year's file is out.
  async addFile(e) {
    e.preventDefault();
    const f = e.target;
    const file = f.file.files[0];
    if (!file) return;
    this.busy = true;
    const res = await this.run(() => store.calendarFile(file, f.name.value));
    this.busy = false;
    if (!res) return;
    this.take(res);
    f.reset();
    toast(t('calendar.added', { n: res.feeds[res.feeds.length - 1].events }));
  }

  async replaceFile(f, e) {
    const file = e.target.files[0];
    e.target.value = '';
    if (!file) return;
    this.busy = true;
    const res = await this.run(() => store.calendarFile(file, '', f.id));
    this.busy = false;
    if (!res) return;
    this.take(res);
    toast(t('calendar.file_replaced', { n: res.feeds.find((x) => x.id === f.id)?.events || 0 }));
  }

  // covers says which days a file has something on, so that the user sees
  // when a year's plan runs out.
  covers(f) {
    if (!f.first) return t('calendar.file_empty');
    if (f.open) return t('calendar.file_open', { n: f.events, first: fmtDate(f.first) });
    return t('calendar.file_status', { n: f.events, first: fmtDate(f.first), last: fmtDate(f.last) });
  }

  async again(f) {
    this.busy = true;
    const res = await this.run(() => store.refreshCalendar(f.id));
    this.busy = false;
    if (res) this.take(res);
  }

  // The address of one's own calendar, shown again against the password:
  // to subscribe to it elsewhere.
  async showAddress(e, f) {
    e.preventDefault();
    const res = await this.run(() => store.calendarAddress(f.id, e.target.password.value));
    if (!res) return;
    this.shown = res.url;
    this.requestUpdate();
  }

  async setEve(f, on) {
    const res = await this.run(() => store.setCalendar(f.id, { eve: on }));
    if (res) this.take(res);
  }

  async remove(f) {
    const res = await this.run(() => store.removeCalendar(f.id));
    if (res) this.take(res);
  }

  render() {
    const feeds = this.feeds || [];
    return html`
      <h2>${t('calendar.title')}</h2>
      <p><small>${t('calendar.about')}</small></p>
      ${feeds.map((f) => html`
        <div class="row calendar-feed"><span class="row-main"><span class="title">${f.name}</span>
          <span class="meta"><span class="chip">${f.file ? t('calendar.file') : f.host}</span>
            <small>${f.file ? this.covers(f) : f.fetched ? t('calendar.status', { n: f.events, ago: fmtAgo(f.fetched) }) : t('calendar.never')}</small>
            ${f.used_up ? html`<small class="error">${t('calendar.file_used_up')}</small>` : nothing}
            ${f.events ? html`<small>${f.people ? t('calendar.people_listed', { n: f.people }) : t('calendar.people_none')}</small>` : nothing}
            ${f.error ? html`<small class="error">${t('calendar.err.' + f.error)}</small>` : nothing}
            ${f.unknown ? html`<small>${t(f.unknown === 1 ? 'calendar.unknown_one' : 'calendar.unknown', { n: f.unknown })}</small>` : nothing}
            ${f.zones ? html`<small>${t(f.zones === 1 ? 'calendar.zones_one' : 'calendar.zones', { n: f.zones })}</small>` : nothing}</span></span>
          <span class="row-actions">
            <label class="check" title=${t('calendar.eve_hint')}><input type="checkbox" .checked=${!!f.eve} @change=${(e) => this.setEve(f, e.target.checked)}> ${t('calendar.eve')}</label>
            ${f.file
            ? html`<label class="button">${t('calendar.file_replace')}<input type="file" accept=".ics,text/calendar" hidden ?disabled=${this.busy} @change=${(e) => this.replaceFile(f, e)}></label>`
            : html`<button ?disabled=${this.busy} @click=${() => this.again(f)}>${t('calendar.again')}</button>
              <button title=${t('calendar.show_hint')} @click=${() => { this.asking = this.asking === f.id ? null : f.id; this.shown = null; this.requestUpdate(); }}>${t('calendar.show')}</button>`}
            <button @click=${() => this.remove(f)}>${t('action.remove')}</button></span></div>
        ${this.asking === f.id ? html`<form class="notice handback" @submit=${(e) => this.showAddress(e, f)}>
          ${this.shown ? html`<code class="token">${this.shown}</code>
            <button type="button" @click=${() => navigator.clipboard?.writeText(this.shown).then(() => toast(t('done.copied')))}>${t('calendar.copy')}</button>
            <button type="button" @click=${() => { this.asking = this.shown = null; this.requestUpdate(); }}>${t('action.close')}</button>`
          : html`<span>${t('calendar.show_hint')}</span>
            <input type="password" name="password" required autocomplete="current-password" placeholder=${t('settings.password_current')}>
            <button type="submit">${t('calendar.show')}</button>`}</form>` : nothing}`)}
      ${feeds.some((f) => f.people) || (this.mine || []).length ? html`
        <div class="field"><label>${t('calendar.mine')}</label>
          <input type="text" autocomplete="off" autocapitalize="off" spellcheck="false" .value=${(this.mine || []).join(', ')}
            @change=${(e) => this.setMine(e.target.value.split(',').map((x) => x.trim()).filter(Boolean))}>
          <small>${t('calendar.mine_hint')}</small>
          ${this.suggest ? html`<div class="suggest"><span>${t('calendar.mine_suggest')}</span>
            <button type="button" class="chip pick" @click=${() => this.setMine([...(this.mine || []), this.suggest])}>${this.suggest}</button></div>` : nothing}</div>` : nothing}
      <form class="password" @submit=${(e) => this.add(e)}>
        <div class="field"><label>${t('calendar.name')}</label>
          <input type="text" name="name" required maxlength="40" placeholder=${t('calendar.name_example')}></div>
        <div class="field"><label>${t('calendar.address')}</label>
          <input type="text" name="url" required maxlength="2000" autocomplete="off" autocapitalize="off" spellcheck="false">
          <small>${t('calendar.address_hint')}</small></div>
        <button type="submit" ?disabled=${this.busy}>${this.busy ? t('calendar.reading') : t('calendar.add')}</button>
      </form>
      <form class="password" @submit=${(e) => this.addFile(e)}>
        <p><small>${t('calendar.file_about')}</small></p>
        <div class="field"><label>${t('calendar.name')}</label>
          <input type="text" name="name" required maxlength="40" placeholder=${t('calendar.file_name_example')}></div>
        <div class="field"><label>${t('calendar.file_pick')}</label>
          <input type="file" name="file" required accept=".ics,text/calendar"></div>
        <button type="submit" ?disabled=${this.busy}>${this.busy ? t('calendar.reading') : t('calendar.file_add')}</button>
      </form>`;
  }
}
customElements.define('gtd-calendars', Calendars);
