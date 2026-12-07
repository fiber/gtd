// Appointments and the user's work: who a call is with (initials of the
// people gtd knows, a count of the others), the project it belongs to, and
// the box in which the user says so by hand. Who is known, the initials,
// the counts and what is small are all decided by the server.
import { store } from './store.js';
import { t, fmtClock } from './i18n.js';
import { View, html, nothing, go, toast } from './widgets.js';

// whoChips: the people of an appointment as small chips. On a small call a
// chip also says how much there is to raise with that person.
export function whoChips(e) {
  return html`
    ${(e.who || []).map((c) => html`<a class="chip link who" href=${'people/' + encodeURIComponent(c.name)}
      title=${c.agenda ? t('appoint.who_agenda', { name: c.name, n: c.agenda }) : c.name}>${c.initials}${c.agenda ? html`<b>${c.agenda}</b>` : nothing}</a>`)}
    ${e.others ? html`<span class="chip who others" title=${t('appoint.others', { n: e.others })}>+${e.others}</span>` : nothing}
    ${e.project ? html`<a class="chip ${e.in_area ? 'context' : 'project'}" href=${(e.in_area ? 'i/' : 'p/') + e.project}>${e.project_title}</a>` : nothing}`;
}

// editButton: the one small control on an appointment's row.
export function editButton(e, open) {
  if (!e.cal) return nothing;
  return html`<button type="button" class="link more ${e.tagged ? 'said' : ''}" title=${t('appoint.edit')} aria-label=${t('appoint.edit')}
    @click=${(ev) => { ev.preventDefault(); open(e); }}>…</button>`;
}

const ref = (e) => ({ cal: e.cal, uid: e.uid, at: e.at });

// openMade makes (once) the action to prepare for an appointment, or the
// note for it, and goes there.
export async function openMade(view, e, notes) {
  const res = await view.run(() => (notes ? store.notesFor(ref(e)) : store.prepareFor(ref(e))));
  if (res) go('/i/' + res.id + (notes && res.made ? '?edit=1' : ''));
}

const dayOf = (iso) => new Intl.DateTimeFormat(store.me.lang, { weekday: 'short', day: 'numeric', month: 'short' }).format(new Date(iso));
export const whenOf = (e) => (e.all_day ? dayOf(e.start) : `${dayOf(e.start)}, ${fmtClock(e.start)} – ${fmtClock(e.end)}`);

// <gtd-appointment>: say whom an appointment is with and which project it
// belongs to, for this one or for every time it repeats; and make what you
// want to have for it. It lies over the page and goes away when done.
class Appointment extends View {
  static properties = { event: {}, projects: { state: true }, busy: { state: true }, known: { state: true }, picked: { state: true }, areas: { state: true }, found: { state: true } };

  // An action or note the user has already, in place of a new one.
  async find(q) {
    if (q.trim().length < 2) { this.found = []; return; }
    const res = await this.run(() => store.pick(q.trim()));
    this.found = (res || []).filter((x) => x.kind === 'action' || x.kind === 'note').slice(0, 6);
  }

  async attach(item, as) {
    const res = await this.run(() => store.attachToAppointment(ref(this.event), item, as));
    if (!res) return;
    this.event = { ...this.event, prep: res.prep, notes: res.notes };
    this.found = [];
    const input = this.querySelector('input[name=find]');
    if (input) input.value = '';
    toast(t(item ? 'appoint.attached' : 'appoint.untied'));
  }

  async reload() {
    const list = await this.run(() => store.projects());
    this.projects = (list || []).filter((p) => p.state === 'active' || p.state === 'someday');
    this.areas = ((await this.run(() => store.areas())) || []).filter((a) => a.state === 'active');
    // The people to tap: everyone gtd knows for this user.
    const people = await this.run(() => store.people());
    this.known = (people?.people || people || []).map((p) => p.name);
  }

  // picked is null until the user touches the people: then gtd goes by the
  // calendar's list or the title, as before. Tapping starts from who is
  // shown on the appointment now.
  current() {
    return this.picked ?? (this.event.who || []).map((c) => c.name);
  }

  toggle(name) {
    const now = this.current();
    const has = now.some((n) => n.toLowerCase() === name.toLowerCase());
    this.picked = has ? now.filter((n) => n.toLowerCase() !== name.toLowerCase()) : [...now, name];
  }

  addTyped(ev) {
    if (ev.key !== 'Enter' && ev.key !== ',') return;
    ev.preventDefault();
    const name = ev.target.value.trim();
    ev.target.value = '';
    if (name && !this.current().some((n) => n.toLowerCase() === name.toLowerCase())) this.picked = [...this.current(), name];
  }

  close(changed) { this.dispatchEvent(new CustomEvent('close', { detail: !!changed })); }

  async save(ev) {
    ev.preventDefault();
    const f = ev.target;
    // A name still in the field counts too; untouched people stay as said before.
    const typed = f.other.value.trim();
    let people = this.picked ?? (this.event.named ? this.current() : null);
    if (typed) people = [...(people ?? this.current()), typed];
    this.busy = true;
    const res = await this.run(() => store.tagAppointment({
      ...ref(this.event), scope: f.scope ? f.scope.value : 'one',
      people, project: f.project.value, info: f.info.checked,
    }));
    this.busy = false;
    if (res) this.close(true);
  }

  async clear() {
    const e = this.event;
    this.busy = true;
    const res = await this.run(() => store.tagAppointment({ ...ref(e), scope: e.tagged || 'one', people: null, project: '' }));
    this.busy = false;
    if (res) this.close(true);
  }

  render() {
    const e = this.event;
    if (!e) return nothing;
    return html`
      <div class="overlay" @click=${(ev) => { if (ev.target === ev.currentTarget) this.close(); }}>
        <form class="dialog appointment" @submit=${(ev) => this.save(ev)} @keydown=${(ev) => { if (ev.key === 'Escape') this.close(); }}>
          <h2>${e.title || t('day.untitled')}</h2>
          <p class="subject">${whenOf(e)} · ${e.calendar}</p>
          <div class="field"><label>${t('appoint.people')}</label>
            <div class="chips people-pick">
              ${[...new Set([...(this.known || []), ...this.current()])].map((n) => html`
                <button type="button" class="chip pick ${this.current().some((x) => x.toLowerCase() === n.toLowerCase()) ? 'on' : ''}"
                  @click=${() => this.toggle(n)}>${n}</button>`)}
            </div>
            <input type="text" name="other" autocomplete="off" placeholder=${t('appoint.people_other')} @keydown=${(ev) => this.addTyped(ev)}>
            <small>${t(e.listed ? 'appoint.people_hint_listed' : 'appoint.people_hint')}</small></div>
          <div class="field"><label>${t('appoint.project')}</label>
            <select name="project">
              <option value="" ?selected=${!e.project}>${t('option.no_project')}</option>
              ${(this.projects || []).length ? html`<optgroup label=${t('nav.projects')}>
                ${this.projects.map((p) => html`<option value=${p.id} ?selected=${p.id === e.project}>${p.title}</option>`)}</optgroup>` : nothing}
              ${(this.areas || []).length ? html`<optgroup label=${t('nav.areas')}>
                ${this.areas.map((a) => html`<option value=${a.id} ?selected=${a.id === e.project}>${a.title}</option>`)}</optgroup>` : nothing}
            </select>
            <small>${t('appoint.project_hint')}</small></div>
          <div class="field">
            <label class="check"><input type="checkbox" name="info" ?checked=${e.info}> <span>${t('appoint.info')}</span></label>
            <small>${t('appoint.info_hint')}</small></div>
          ${e.repeats ? html`<div class="field"><label>${t('appoint.scope')}</label>
            <label class="check"><input type="radio" name="scope" value="series" ?checked=${e.tagged !== 'one'}> <span>${t('appoint.scope_series')}</span></label>
            <label class="check"><input type="radio" name="scope" value="one" ?checked=${e.tagged === 'one'}> <span>${t('appoint.scope_one')}</span></label></div>` : nothing}
          <div class="buttons">
            <button class="primary" type="submit" ?disabled=${this.busy}>${t('action.save')}</button>
            ${e.tagged ? html`<button type="button" ?disabled=${this.busy} @click=${() => this.clear()}>${t('appoint.clear')}</button>` : nothing}
            <button type="button" class="link" @click=${() => this.close()}>${t('action.cancel')}</button>
          </div>
          <div class="buttons made">
            <button type="button" @click=${() => openMade(this, e, false)}>${t(e.prep ? 'appoint.prep_open' : 'appoint.prep')}</button>
            ${e.prep ? html`<button type="button" class="x" title=${t('appoint.untie')} aria-label=${t('appoint.untie')} @click=${() => this.attach('', 'prep')}>×</button>` : nothing}
            <button type="button" @click=${() => openMade(this, e, true)}>${t(e.notes ? 'appoint.notes_open' : 'appoint.notes')}</button>
            ${e.notes ? html`<button type="button" class="x" title=${t('appoint.untie')} aria-label=${t('appoint.untie')} @click=${() => this.attach('', 'notes')}>×</button>` : nothing}
            <small>${t(e.project ? 'appoint.made_hint' : 'appoint.made_hint_own')}</small></div>
          <div class="field"><label>${t('appoint.attach')}</label>
            <input type="text" name="find" autocomplete="off" placeholder=${t('appoint.attach_find')} @input=${(ev) => this.find(ev.target.value)}>
            ${(this.found || []).map((x) => html`<button type="button" class="chip pick" @click=${() => this.attach(x.id)}>${t('kind.' + x.kind)}: ${x.title}</button>`)}
            <small>${t('appoint.attach_hint')}</small></div>
        </form>
      </div>`;
  }
}
customElements.define('gtd-appointment', Appointment);
