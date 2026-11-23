// Contacts: what the user's imported address book knows about someone, at
// hand where the work is. gtd imports contacts and never edits them. Every
// link on a card (call, mail, Teams, website) is built by the server from
// the card; this file only shows them.
import { store } from './store.js';
import { t, fmtAgo } from './i18n.js';
import { View, html, nothing, toast } from './widgets.js';

// birthday shows "--04-12" or "1985-04-12" as the user reads a date.
export function birthday(b) {
  if (!b) return '';
  const known = !b.startsWith('--');
  const [y, m, d] = (known ? b : '2000' + b.slice(1)).split('-').map(Number);
  return new Intl.DateTimeFormat(store.me.lang, known ? { day: 'numeric', month: 'long', year: 'numeric' } : { day: 'numeric', month: 'long' })
    .format(new Date(y, m - 1, d));
}

const kindOf = (note) => ({ cell: t('contact.kind_cell'), work: t('contact.kind_work'), home: t('contact.kind_home'), fax: t('contact.kind_fax') })[note] || '';

// changed shows "2009-03" as a month and a year: when the address book last
// touched the entry. An old entry looks its age; gtd judges nothing.
function changed(ym) {
  const [y, m] = ym.split('-').map(Number);
  return new Intl.DateTimeFormat(store.me.lang, { month: 'long', year: 'numeric' }).format(new Date(y, m - 1, 1));
}

// link is one way to reach the contact. Calling and writing leave gtd for
// the phone, the mail program or Teams; a website opens beside it.
function link(l) {
  switch (l.kind) {
    case 'phone':
      return html`<a class="button reach phone" href=${l.href}><b>${t('contact.call')}</b> ${l.label}${l.note && kindOf(l.note) ? html` <small>${kindOf(l.note)}</small>` : nothing}</a>`;
    case 'mail':
      return html`<a class="button reach mail" href=${l.href}><b>${t('contact.mail')}</b> ${l.label}</a>`;
    case 'teams_call':
      return html`<a class="button reach teams" href=${l.href} target="_blank" rel="noopener" title=${l.label}>${t('contact.teams_call')}</a>`;
    case 'teams_chat':
      return html`<a class="button reach teams" href=${l.href} target="_blank" rel="noopener" title=${l.label}>${t('contact.teams_chat')}</a>`;
    case 'site':
      return html`<a class="button reach site" href=${l.href} target="_blank" rel="noopener"><b>${t('contact.site')}</b> ${l.label}</a>`;
    default:
      return nothing;
  }
}

// contactCard renders a card. A mail address and its two Teams links stay
// together on a line. open: link the name to the person's page.
export function contactCard(card, open) {
  if (!card) return nothing;
  const lines = [];
  for (const l of card.links) {
    if (l.kind === 'teams_call' || l.kind === 'teams_chat') lines[lines.length - 1].push(l);
    else lines.push([l]);
  }
  return html`
    <section class="contact-card">
      <header>
        ${open ? html`<a class="name" href=${'people/' + encodeURIComponent(card.name)}>${card.name}</a>` : html`<span class="name">${card.name}</span>`}
        ${card.org ? html`<span class="org">${card.org}</span>` : nothing}
        ${card.birthday ? html`<span class="chip birthday">${t('contact.birthday', { day: birthday(card.birthday) })}</span>` : nothing}
        ${card.changed ? html`<span class="changed">${t('contact.changed', { when: changed(card.changed) })}</span>` : nothing}
      </header>
      ${lines.length ? lines.map((line) => html`<div class="reach-line">${line.map(link)}</div>`) : html`<p class="none">${t('contact.nothing')}</p>`}
    </section>`;
}

// <gtd-contact-pick>: a text field for a contact's name that offers the
// user's contacts while they type. The server looks them up; the page never
// holds the whole list.
class ContactPick extends View {
  static properties = { value: {}, found: { state: true } };

  lookup(q) {
    clearTimeout(this._wait);
    this._wait = setTimeout(async () => {
      try {
        this.found = q.trim() ? await store.lookupContacts(q.trim()) : [];
      } catch { /* the field works without suggestions */ }
    }, 200);
  }

  render() {
    return html`
      <input type="text" maxlength="200" .value=${this.value || ''} list="contact-names" placeholder=${t('contact.pick')}
        @input=${(e) => this.lookup(e.target.value)}
        @change=${(e) => this.dispatchEvent(new CustomEvent('pick', { detail: e.target.value.trim().replace(/\s+/g, ' ') }))}>
      <datalist id="contact-names">${(this.found || []).map((c) => html`<option value=${c.name}>${c.org || ''}</option>`)}</datalist>`;
  }
}
customElements.define('gtd-contact-pick', ContactPick);

// <gtd-contact-find>: look someone up in the contacts, on the People page.
class ContactFind extends View {
  static properties = { found: { state: true }, q: { state: true } };

  lookup(q) {
    this.q = q.trim();
    clearTimeout(this._wait);
    this._wait = setTimeout(async () => {
      try {
        this.found = this.q ? await store.lookupContacts(this.q) : null;
      } catch { /* shown as nothing found */ }
    }, 200);
  }

  render() {
    if (!store.me.contacts) return nothing;
    return html`
      <div class="contact-find">
        <input type="search" placeholder=${t('contact.find', { n: store.me.contacts })} @input=${(e) => this.lookup(e.target.value)}>
        ${this.found ? this.found.length ? this.found.map((c) => html`
          <div class="row"><a class="row-main" href=${'people/' + encodeURIComponent(c.name)}>
            <span class="title">${c.name}</span>${c.org ? html`<span class="meta"><span class="chip">${c.org}</span></span>` : nothing}</a></div>`)
          : html`<p class="empty">${t('contact.none_found')}</p>` : nothing}
      </div>`;
  }
}
customElements.define('gtd-contact-find', ContactFind);

// <gtd-contacts>: the import, in Settings. A new file replaces the list.
class Contacts extends View {
  static properties = { info: { state: true }, busy: { state: true }, asking: { state: true } };

  async reload() {
    this.info = await this.run(() => store.contactsInfo());
  }

  async upload(e) {
    const file = e.target.files[0];
    e.target.value = '';
    if (!file) return;
    this.busy = true;
    const res = await this.run(() => store.importContacts(file));
    this.busy = false;
    if (!res) return;
    this.info = res;
    toast(t(res.cut ? 'contacts.imported_cut' : 'contacts.imported', { n: res.count }));
  }

  async removeAll() {
    this.asking = false;
    const res = await this.run(() => store.removeContacts());
    if (res) this.info = res;
  }

  render() {
    const i = this.info;
    return html`
      <h2>${t('contacts.title')}</h2>
      <p><small>${t('contacts.about')}</small></p>
      ${i && i.count ? html`<p class="notice">${t('contacts.status', { n: i.count, b: i.birthdays, ago: fmtAgo(i.imported) })}
        ${i.cut ? html` ${t('contacts.cut')}` : nothing}
        ${i.muted ? html` ${t(i.muted === 1 ? 'contacts.muted_one' : 'contacts.muted', { n: i.muted })}
          <button class="link" @click=${async () => { const res = await this.run(() => store.unmuteBirthdays()); if (res) this.info = res; }}>${t('contacts.unmute')}</button>` : nothing}</p>` : nothing}
      <div class="buttons">
        <label class="button ${this.busy ? 'busy' : ''}">${this.busy ? t('contacts.reading') : t(i && i.count ? 'contacts.replace' : 'contacts.upload')}
          <input type="file" accept=".vcf,text/vcard,text/x-vcard" hidden ?disabled=${this.busy} @change=${(e) => this.upload(e)}></label>
        ${i && i.count ? this.asking
          ? html`<span>${t('contacts.remove_sure', { n: i.count })}</span>
            <button class="primary" @click=${() => this.removeAll()}>${t('action.remove')}</button>
            <button @click=${() => { this.asking = false; }}>${t('action.cancel')}</button>`
          : html`<button @click=${() => { this.asking = true; }}>${t('contacts.remove_all')}</button>` : nothing}
      </div>
      <p><small>${t('contacts.privacy')}</small></p>`;
  }
}
customElements.define('gtd-contacts', Contacts);
