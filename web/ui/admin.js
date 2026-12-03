// Administration for the users listed under `admins` in the server's config:
// users and shared spaces. It asks for the admin's password and stays open
// for a quarter of an hour. Backups, export and import stay on the command
// line.
import { store } from './store.js';
import { t } from './i18n.js';
import { View, html, nothing, toast } from './widgets.js';

class Admin extends View {
  static properties = { locked: { state: true }, users: { state: true }, spaces: { state: true }, error: { state: true }, preview: { state: true }, fix: { state: true } };

  async reload() {
    try {
      [this.users, this.spaces] = await Promise.all([store.adminUsers(), store.adminSpaces()]);
      this.locked = false;
    } catch (e) {
      this.locked = true;
      if (e.message !== 'admin.locked') this.error = t(e.message);
    }
  }

  // act runs an admin call, shows what went wrong, and reloads the lists.
  async act(f, done) {
    this.error = null;
    try {
      await f();
      if (done) toast(t(done));
    } catch (e) {
      if (e.message === 'admin.locked') this.locked = true;
      else this.error = t(e.message);
    }
    if (!this.locked) await this.reload();
  }

  async unlock(e) {
    e.preventDefault();
    this.error = null;
    try {
      await store.adminUnlock(e.target.password.value);
      await this.reload();
    } catch (err) {
      this.error = t(err.message);
    }
  }

  addUser(e) {
    e.preventDefault();
    const f = e.target;
    const id = f.id.value.trim().toLowerCase();
    this.act(async () => {
      await store.adminAddUser({ id, name: f.name.value.trim() });
      if (f.password.value) await store.adminSetPassword(id, f.password.value);
      f.reset();
    }, 'admin.user_added');
  }

  // Dissolving a shared space: first what it would move, then, on a second
  // press, the move itself. It cannot be taken back from here.
  async dissolve(sp, into, dry) {
    this.error = null;
    try {
      const rep = await store.adminDissolve(sp.id, into, dry);
      this.preview = dry ? rep : null;
      if (!dry) {
        toast(t('admin.dissolve_done', { name: sp.name }));
        await store.loadMe();
        document.querySelector('gtd-app').requestUpdate();
        await this.reload();
      }
    } catch (e) {
      if (e.message === 'admin.locked') this.locked = true;
      else this.error = t(e.message);
    }
  }

  // A space dissolved before the fix lost its actions' agendas with other
  // members and its own places: first what would be put back, then doing it.
  async repair(sp, dry) {
    this.error = null;
    try {
      const rep = await store.adminRepair(sp.id, dry);
      this.fix = dry ? rep : null;
      if (!dry) {
        toast(t('admin.repair_done', { n: rep.items }));
        await store.loadMe();
      }
    } catch (e) {
      if (e.message === 'admin.locked') this.locked = true;
      else this.error = t(e.message);
    }
  }

  setPassword(e, id) {
    e.preventDefault();
    const f = e.target;
    this.act(async () => { await store.adminSetPassword(id, f.password.value); f.reset(); }, 'admin.password_set');
  }

  when(ts) {
    return new Date(ts).toLocaleString(document.documentElement.lang || undefined, { dateStyle: 'medium', timeStyle: 'short' });
  }

  addSpace(e) {
    e.preventDefault();
    const f = e.target;
    const members = [...f.querySelectorAll('input[name=member]:checked')].map((x) => x.value);
    this.act(async () => {
      await store.adminAddSpace({ id: f.id.value.trim().toLowerCase(), name: f.name.value.trim(), members });
      f.reset();
    }, 'admin.space_added');
  }

  render() {
    if (this.locked === undefined) return nothing;
    if (this.locked) {
      return html`
        <header class="bar"><h1>${t('nav.admin')}</h1></header>
        <form class="password" @submit=${(e) => this.unlock(e)}>
          <p>${t('admin.unlock_why')}</p>
          <div class="field"><label>${t('settings.password_current')}</label>
            <input type="password" name="password" autocomplete="current-password" required></div>
          ${this.error ? html`<p class="error">${this.error}</p>` : nothing}
          <button type="submit" class="primary">${t('admin.unlock')}</button>
        </form>`;
    }
    const users = this.users || [];
    return html`
      <header class="bar"><h1>${t('nav.admin')}</h1></header>
      ${this.error ? html`<p class="error">${this.error}</p>` : nothing}
      <section class="settings admin">
        <h2>${t('admin.users')}</h2>
        ${users.map((u) => html`
          <div class="row"><span class="row-main"><span class="title">${u.name || u.id}</span>
            <span class="meta"><span class="chip">${u.id}</span>
              ${u.admin ? html`<span class="chip owner">${t('admin.is_admin')}</span>` : nothing}
              ${u.disabled ? html`<span class="chip stuck">${t('admin.deactivated')}</span>` : nothing}
              ${u.password ? nothing : html`<span class="chip waiting">${t('admin.no_password')}</span>`}
              <small>${u.login ? t('admin.presence', { login: this.when(u.login), seen: this.when(u.seen) }) : t('admin.never')}</small></span></span>
            ${u.id === store.me.user.id ? nothing : html`<button type="button"
              @click=${() => this.act(() => store.adminSetUser(u.id, { disabled: !u.disabled }))}>${t(u.disabled ? 'admin.activate' : 'admin.deactivate')}</button>`}
            <form class="row-actions" @submit=${(e) => this.setPassword(e, u.id)}>
              <input type="password" name="password" minlength="8" maxlength="72" required placeholder=${t('settings.password_new')} autocomplete="new-password">
              <button type="submit">${t('admin.set_password')}</button></form></div>`)}
        <form class="password" @submit=${(e) => this.addUser(e)}>
          <div class="field"><label>${t('admin.user_id')}</label><input type="text" name="id" required pattern="[a-z0-9]([a-z0-9]|-)*" maxlength="64" autocapitalize="off">
            <small>${t('admin.id_hint')}</small></div>
          <div class="field"><label>${t('admin.user_name')}</label><input type="text" name="name" required></div>
          <div class="field"><label>${t('admin.first_password')}</label><input type="password" name="password" minlength="8" maxlength="72" autocomplete="new-password"></div>
          <button type="submit">${t('admin.add_user')}</button>
          <p><small>${t('admin.operator_note')}</small></p>
        </form>

        <h2>${t('admin.spaces')}</h2>
        ${(this.spaces || []).map((sp) => html`
          <div class="row"><span class="row-main"><span class="title">${sp.name}</span>
            <span class="meta"><span class="chip">${sp.id}</span>${sp.docs ? nothing : html`<span class="chip waiting" title=${t('admin.docs_legacy')}>${t('admin.legacy')}</span>`}</span></span></div>
          <div class="chips members">${users.filter((u) => !u.service).map((u) => {
            const on = (sp.members || []).includes(u.id);
            return html`<button type="button" class="chip pick ${on ? 'on' : ''}" title=${t(on ? 'admin.remove_member' : 'admin.add_member')}
              @click=${() => this.act(() => store.adminSetMember(sp.id, u.id, !on))}>${u.name || u.id}</button>`;
          })}</div>
          ${(sp.members || []).length ? html`<div class="dissolve">
            <small>${t('admin.dissolve_about')}</small>
            ${sp.members.map((m) => html`<button type="button" @click=${() => this.dissolve(sp, m, true)}>${t('admin.dissolve_into', { name: users.find((u) => u.id === m)?.name || m })}</button>`)}
            ${this.preview?.space === sp.id ? html`<p class="notice">
              <span>${t('admin.dissolve_preview', { n: Object.values(this.preview.items).reduce((a, b) => a + b, 0), name: this.preview.into })}
                ${Object.entries(this.preview.items).map(([k, n]) => html`<span class="chip">${n} × ${t('kind.' + k)}</span> `)}
                ${Object.entries(this.preview.others || {}).map(([who, n]) => html`<br>${t('admin.dissolve_others', { n, who, name: this.preview.into })}`)}</span>
              <button type="button" class="primary" @click=${() => this.dissolve(sp, this.preview.into, false)}>${t('admin.dissolve_do')}</button>
              <button type="button" @click=${() => { this.preview = null; }}>${t('action.cancel')}</button></p>` : nothing}
          </div>` : html`<div class="dissolve"><small>${t('admin.dissolved')}</small>
            <button type="button" @click=${() => this.repair(sp, true)}>${t('admin.repair')}</button>
            ${this.fix?.space === sp.id ? html`<p class="notice">
              <span>${this.fix.items ? t('admin.repair_preview', { n: this.fix.items, people: (this.fix.people || []).join(', ') || '–', places: (this.fix.places || []).join(', ') || '–' }) : t('admin.repair_none')}</span>
              ${this.fix.items ? html`<button type="button" class="primary" @click=${() => this.repair(sp, false)}>${t('admin.repair_do')}</button>` : nothing}
              <button type="button" @click=${() => { this.fix = null; }}>${t('action.close')}</button></p>` : nothing}
          </div>`}`)}
        <form class="password" @submit=${(e) => this.addSpace(e)}>
          <div class="field"><label>${t('admin.space_id')}</label><input type="text" name="id" required pattern="[a-z0-9]([a-z0-9]|-)*" maxlength="64" autocapitalize="off">
            <small>${t('admin.id_hint')}</small></div>
          <div class="field"><label>${t('admin.space_name')}</label><input type="text" name="name" required></div>
          <div class="field"><label>${t('admin.members')}</label>
            <div class="chips">${users.filter((u) => !u.service).map((u) => html`
              <label class="check"><input type="checkbox" name="member" value=${u.id}> ${u.name || u.id}</label>`)}</div>
            <small>${t('admin.members_hint')}</small></div>
          <button type="submit">${t('admin.add_space')}</button>
        </form>
      </section>`;
  }
}
customElements.define('gtd-admin', Admin);
