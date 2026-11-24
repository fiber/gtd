// store.js is the single data layer. Components never call fetch themselves.
// Online it reads from the API. The offline source (IndexedDB) arrives with M3.
// It holds no GTD rules: it asks the server and passes on what the user did.

// BASE is the path the app is served under ("/gtd"), taken from the page's
// <base href>. Everything the app addresses is below it, so the same build
// runs under any server that forwards that path.
export const BASE = new URL(document.baseURI).pathname.replace(/\/$/, '');

export class ApiError extends Error {
  constructor(status, body) {
    super(body.error || `HTTP ${status}`);
    this.status = status;
    this.field = body.field;
  }
}

async function request(method, path, body, raw) {
  const init = { method, headers: {}, credentials: 'same-origin' };
  if (raw) {
    init.body = body;
  } else if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  // "Failed to fetch" is the browser saying that no answer came at all: the
  // network dropped, the server was restarting, something in between cut the
  // connection. A read is tried once more; then the error says which request
  // it was, and the console has the details.
  let res;
  for (let attempt = 0; ; attempt++) {
    try {
      res = await fetch(BASE + '/api/v1' + path, init);
      break;
    } catch (e) {
      if (method === 'GET' && attempt === 0) {
        await new Promise((r) => setTimeout(r, 400));
        continue;
      }
      console.warn(`gtd: no answer to ${method} ${path} (${navigator.onLine ? 'online' : 'offline'}):`, e);
      const err = new ApiError(0, { error: navigator.onLine ? 'net.no_answer' : 'net.offline' });
      err.what = `${method} ${path.split('?')[0]}`;
      throw err;
    }
  }
  let data = {};
  try { data = await res.json(); } catch { /* no JSON body */ }
  if (res.status === 401 && path !== '/login') {
    store.me = null;
    window.dispatchEvent(new CustomEvent('gtd-auth'));
  }
  if (!res.ok) throw new ApiError(res.status, data);
  return data;
}

const get = (path) => request('GET', path);
const post = (path, body) => request('POST', path, body ?? {});
const put = (path, body) => request('PUT', path, body ?? {});
const query = (params) => {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params || {})) {
    for (const x of [].concat(v)) if (x !== undefined && x !== null && x !== '') q.append(k, x);
  }
  const s = q.toString();
  return s ? '?' + s : '';
};

// changed tells every view that data changed, so lists and counts reload.
const changed = (detail) => window.dispatchEvent(new CustomEvent('gtd-changed', { detail }));

export const store = {
  me: null, // {user, lang, spaces, today, presets, server}

  // The server is told where the user is (the browser's time zone), so that
  // days and appointments are read there also on pages that do not say so.
  async loadMe() {
    let tz = '';
    try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ''; } catch { /* then the server keeps what it knows */ }
    this.me = await get('/me' + query({ tz }));
    return this.me;
  },
  async login(user, password) {
    await post('/login', { user, password });
    return this.loadMe();
  },
  async logout() {
    await post('/logout');
    this.me = null;
    window.dispatchEvent(new CustomEvent('gtd-auth'));
  },
  async setMe(patch) {
    this.me = await put('/me', patch);
    return this.me;
  },
  space(id) {
    return this.me.spaces.find((s) => s.id === id);
  },

  // Reads.
  inbox: () => get('/inbox'),
  suggestInbox: () => post('/inbox/suggest', {}),
  item: (id) => get('/items/' + encodeURIComponent(id)),
  comments: (id) => get(`/items/${encodeURIComponent(id)}/comments`),
  engage: (params) => get('/engage' + query(params)),
  suggestLabels: () => post('/engage/suggest', {}),
  day: (params) => get('/day' + query(params)),
  weeks: (params) => get('/weeks' + query(params)),
  calendars: () => get('/me/calendars'),
  addCalendar: (name, url) => post('/me/calendars', { name, url }),
  refreshCalendar: (id) => post(`/me/calendars/${encodeURIComponent(id)}/refresh`),
  removeCalendar: (id) => request('DELETE', '/me/calendars/' + encodeURIComponent(id)),
  // A calendar that comes as a file: a new one (name), or a newer file for one that is there (id).
  calendarFile(file, name, id) {
    const form = new FormData();
    if (name) form.append('name', name);
    form.append('file', file, file.name);
    return request('POST', id ? `/me/calendars/${encodeURIComponent(id)}/refresh` : '/me/calendars', form, true);
  },
  contactsInfo: () => get('/me/contacts'),
  async importContacts(file) {
    const form = new FormData();
    form.append('file', file, file.name);
    const res = await request('POST', '/me/contacts', form, true);
    store.me.contacts = res.count;
    return res;
  },
  async removeContacts() {
    const res = await request('DELETE', '/me/contacts');
    store.me.contacts = 0;
    return res;
  },
  lookupContacts: (q) => get('/contacts' + query({ q })),
  setPersonMails: (name, mails) => put(`/people/${encodeURIComponent(name)}/mails`, { mails }),
  setPersonContact: (name, contact) => put(`/people/${encodeURIComponent(name)}/contact`, { contact }),
  setMyMails: (mails) => put('/me/mails', { mails }),
  showBirthday: (name, show) => put(`/people/${encodeURIComponent(name)}/birthday`, { show }),
  unmuteBirthdays: () => request('DELETE', '/me/contacts/muted'),
  tagAppointment: (tag) => put('/appointments/tag', tag),
  async prepareFor(ref) {
    const res = await post('/appointments/prepare', ref);
    if (res.made) changed({});
    return res;
  },
  async notesFor(ref) {
    const res = await post('/appointments/notes', ref);
    if (res.made) changed({});
    return res;
  },
  proposeSteps: (project) => post(`/projects/${encodeURIComponent(project)}/steps`, {}),
  async addSteps(project, steps) {
    const res = await post(`/projects/${encodeURIComponent(project)}/steps`, { add: steps });
    changed(res);
    return res;
  },
  reviewPrep: (ask) => (ask ? post('/review/prep', {}) : get('/review/prep')),
  people: () => get('/people'),
  person: (name) => get('/people/' + encodeURIComponent(name)),
  setTalked: (name, clear) => put(`/people/${encodeURIComponent(name)}/talked`, { clear: !!clear }),
  briefMe: (name) => post(`/people/${encodeURIComponent(name)}/brief`, {}),
  afterTalk: (name, notes) => post(`/people/${encodeURIComponent(name)}/after`, { notes }),
  async saveTalk(name, talk) {
    const res = await post(`/people/${encodeURIComponent(name)}/talk`, talk);
    changed({});
    return res;
  },
  nudge: (id) => post(`/items/${encodeURIComponent(id)}/nudge`, {}),
  ask: (question) => post('/ask', { question }),
  projects: () => get('/projects'),
  plan: (id) => get('/plan/' + encodeURIComponent(id)),
  board: (params) => get('/board' + query(params)),
  areas: () => get('/areas'),
  notes: (params) => get('/notes' + query(params)),
  ideas: () => get('/ideas'),
  // Structure for notes (notestruct.js): everything is worked out by the server.
  notesMap: (archived) => get('/notes/map' + query({ archived: archived ? '1' : '' })),
  nameGroups: (archived) => post('/notes/map/names' + query({ archived: archived ? '1' : '' })),
  linksPass: () => get('/notes/links'),
  noteLinks: (id) => get(`/items/${encodeURIComponent(id)}/links`),
  async acceptLinks(id, targets) {
    const res = await post(`/items/${encodeURIComponent(id)}/links`, { targets });
    changed(res);
    return res;
  },
  async seeAlso(id, to) {
    const res = await post(`/items/${encodeURIComponent(id)}/seealso`, { to });
    changed(res);
    return res;
  },
  proposeStructure: (id) => post(`/items/${encodeURIComponent(id)}/structure`),
  thinNotes: () => get('/notes/thin'),
  keepThin: (id, keep) => put('/notes/thin/keep', { id, keep }),
  forgetKept: () => request('DELETE', '/notes/thin/keep'),
  help: () => get('/help'),
  search: (q, opts = {}) => get('/search' + query({ q, ...opts })),
  // The passages closest to a text selected in an item.
  like: (text, from) => post('/like', { text, from }),
  // Which block of an item's page holds a place in its text (a hit's).
  blockAt: (id, at) => get(`/items/${encodeURIComponent(id)}/block` + query({ at })),
  pick: (q) => get('/pick' + query({ q })),
  options: (space) => get(`/spaces/${encodeURIComponent(space)}/options`),
  templates: (space) => get(`/spaces/${encodeURIComponent(space)}/templates`),
  render: (item, text) => post('/render', { item, text }),
  aiStatus: () => get('/ai/status'),

  // Writes. Every change to an item is an op; the server validates it.
  async ops(space, ops) {
    const res = await post('/ops', { space, ops });
    changed(res);
    return res;
  },
  patch(item, changes) {
    return this.ops(item.space, [{
      type: 'patch', item: item.id, base_rev: item.rev,
      // The old value goes along: if the item moved on meanwhile (another op
      // raised its rev), the server still accepts a change to a field that
      // nobody else touched.
      changes: Object.entries(changes).map(([field, value]) => ({ field, old: item[field], new: value })),
    }]);
  },
  transition(item, state) {
    return this.ops(item.space, [{
      type: 'transition', item: item.id, base_rev: item.rev, changes: [{ field: 'state', new: state }],
    }]);
  },
  create(space, fields) {
    return this.ops(space, [{ type: 'create', payload: fields }]);
  },
  comment(item, body) {
    return this.ops(item.space, [{ type: 'comment', item: item.id, payload: { body } }]);
  },
  // to says where it belongs, if not simply here: { link } sends it on to a
  // linked server, { space } is what Clarify will propose.
  async capture(text, files, to = {}) {
    let res;
    if (files && files.length) {
      const form = new FormData();
      form.append('text', text);
      for (const [k, v] of Object.entries(to)) form.append(k, v);
      for (const f of files) form.append('file', f, f.name);
      res = await request('POST', '/capture', form, true);
    } else {
      res = await post('/capture', { text, ...to });
    }
    changed();
    return res;
  },
  async attach(item, file) {
    const form = new FormData();
    form.append('file', file, file.name);
    const att = await request('POST', '/attachments', form, true);
    await this.ops(item.space, [{ type: 'attach', item: item.id, payload: att }]);
    return att;
  },
  // detach takes an attachment off an item; its tokens leave the text with it.
  detach: (item, att) => store.ops(item.space, [{ type: 'detach', item: item.id, payload: { sha256: att.sha256 } }]),
  async dismiss(seq) {
    await post(`/notifications/${seq}/dismiss`);
    changed();
  },
  async saveTemplates(space, yaml) {
    const res = await put(`/spaces/${encodeURIComponent(space)}/templates`, { yaml });
    await this.loadMe();
    return res;
  },

  // Wizards: the server holds the step machine, the client renders its steps.
  setPeople: (space, people) => put(`/spaces/${encodeURIComponent(space)}/people`, { people }),
  setSpaceContexts: (space, contexts) => put(`/spaces/${encodeURIComponent(space)}/contexts`, { contexts }),
  suggestTaskLines: (id) => post(`/items/${encodeURIComponent(id)}/tasklines`, {}),
  addTaskLines: (id, lines) => post(`/items/${encodeURIComponent(id)}/tasklines`, { accept: lines }),
  setOwnAI: async (cfg) => { store.me.ai = await put('/me/ai', cfg); },
  removeOwnAI: async () => { store.me.ai = await request('DELETE', '/me/ai'); },
  setAIPolicy: (space, policy) => put(`/spaces/${encodeURIComponent(space)}/ai`, { policy }),
  handOver: (id, link) => post(`/items/${encodeURIComponent(id)}/handover`, { link }),
  handBackLink: (id, why) => post(`/items/${encodeURIComponent(id)}/handback`, { why }),
  moveItem: (id, space, confirm) => post(`/items/${encodeURIComponent(id)}/move`, { space, confirm: !!confirm }),
  stopReview: () => request('DELETE', '/wizard/review'),
  tokens: () => get('/me/tokens'),
  addToken: (label, scope, local) => post('/me/tokens', { label, scopes: [scope || 'capture'], local: !!local && scope === 'mcp' }),
  setTokenLocal: (id, local) => put('/me/tokens/' + encodeURIComponent(id), { local }),
  setTerms: (space, terms, tier) => put(`/spaces/${encodeURIComponent(space)}/terms`, { terms, tier }),
  setLinkLocal: (name, local) => put('/me/links/' + encodeURIComponent(name), { local }),
  agents: () => get('/agents'),
  removeToken: (id) => request('DELETE', '/me/tokens/' + encodeURIComponent(id)),
  // Document sources: sets of files that live elsewhere and are followed
  // (`gtd docs sync`). The app lists them and can take one away.
  docs: () => get('/docs'),
  removeDocs: (name) => request('DELETE', '/docs/' + encodeURIComponent(name)),
  adminUnlock: (password) => post('/admin/unlock', { password }),
  adminUsers: () => get('/admin/users'),
  adminSpaces: () => get('/admin/spaces'),
  adminAddUser: (user) => post('/admin/users', user),
  adminSetUser: (id, change) => put('/admin/users/' + encodeURIComponent(id), change),
  adminSetPassword: (id, password) => put(`/admin/users/${encodeURIComponent(id)}/password`, { password }),
  adminAddSpace: (space) => post('/admin/spaces', space),
  adminSetMember: (space, user, member) => request(member ? 'PUT' : 'DELETE', `/admin/spaces/${encodeURIComponent(space)}/members/${encodeURIComponent(user)}`),
  links: () => get('/me/links'),
  addLink: (link) => post('/me/links', link),
  pauseLink: (name, off) => put('/me/links/' + encodeURIComponent(name), { off }),
  removeLink: (name) => request('DELETE', '/me/links/' + encodeURIComponent(name)),
  changePassword: (current, password) => put('/me/password', { current, password }),
  async setPIN(password, pin) { await put('/me/pin', { password, pin }); store.me.pin = true; },
  unlockNotes: (pin) => post('/me/notes/unlock', { pin }),
  lockNotes: () => post('/me/notes/lock', {}),
  wizardStart: (kind, item, skip) => post(`/wizard/${kind}/start`, { item: item || '', skip: skip || 0 }),
  async wizardStep(kind, session, input) {
    const res = await post(`/wizard/${kind}/${session}/step`, input);
    if (res.done) changed(res);
    return res;
  },
};
