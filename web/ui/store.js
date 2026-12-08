// store.js is the single data layer. Components never call fetch themselves.
// It reads from the API, keeps the answers of the user's lists and items on
// the device (offline.js), and shows the kept answer, with its age, when the
// server cannot be reached (OFFLINE.md). What the user does without a
// connection and that may wait (a capture, done, add) goes into a queue and
// is sent later; the server decides what becomes of it.
// It holds no GTD rules: it asks the server and passes on what the user did.
import { offline } from './offline.js';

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

// net is what the app knows about the connection: whether the last request
// got an answer, how old the oldest kept answer on screen is, and how much
// is waiting to be sent. The title bar shows it (event "gtd-net").
export const net = { offline: false, asOf: 0, told: false, queued: 0, syncing: false };
function setNet(patch) {
  const before = JSON.stringify(net);
  Object.assign(net, patch);
  if (JSON.stringify(net) !== before) window.dispatchEvent(new CustomEvent('gtd-net'));
}

// Which reads are kept on this device: the user's lists and the pages of
// their items. Searches, settings, tokens, files and everything else is
// asked anew each time and is not there without a connection. The server
// can still say of any answer that it must not be kept (an item behind the
// PIN): then it is not, and a copy from before is removed.
const KEEP = [/^\/me$/, /^\/inbox$/, /^\/engage$/, /^\/projects$/, /^\/plan\/[^/]+$/, /^\/items\/[^/]+(\/comments)?$/, /^\/notes$/,
  /^\/areas$/, /^\/day$/, /^\/weeks$/, /^\/people(\/[^/]+)?$/, /^\/agents$/];
const MAX_ANSWER = 2 << 20; // one answer of more than 2 MB is not kept
const MAX_KEPT = 40 << 20; // fetching ahead stops at 40 MB on the device
const MAX_FILES = 20 << 20; // files of one capture made without a connection

// keepKey is the name an answer is kept under: the request without the
// time zone (it is the device's own), and null for what is not kept, such
// as a list narrowed by words typed.
function keepKey(path) {
  const [p, q = ''] = path.split('?');
  const params = new URLSearchParams(q);
  params.delete('tz');
  if (!KEEP.some((re) => re.test(p)) || ['q', 'similar', 'meaning'].some((k) => params.get(k))) return null;
  params.sort();
  let plain = p;
  try { plain = decodeURIComponent(p); } catch { /* as it is */ }
  const s = params.toString();
  return plain + (s ? '?' + s : '');
}

async function request(method, path, body, raw, opts = {}) {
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
  let data = {};
  for (let attempt = 0; ; attempt++) {
    let failed;
    try {
      res = await fetch(BASE + '/api/v1' + path, init);
      data = {};
      try { data = await res.json(); } catch { /* no JSON body */ }
      // A gateway in front that cannot reach the server answers 502 to 504
      // with a page of its own: that is no answer of gtd's either.
      if (res.status < 502 || res.status > 504 || data.error) break;
      failed = new Error('HTTP ' + res.status + ' from a gateway');
    } catch (e) {
      failed = e;
    }
    if (method === 'GET' && attempt === 0 && !net.offline && navigator.onLine) {
      await new Promise((r) => setTimeout(r, 400));
      continue;
    }
    // No answer. A read that was kept is shown as it was, with its age.
    const key = method === 'GET' ? keepKey(path) : null;
    const user = store.me?.user?.id || (await offline.who())?.user;
    const rec = key && user && !opts.fresh ? await offline.kept(user, key) : null;
    if (rec) {
      setNet({ offline: true, asOf: net.asOf ? Math.min(net.asOf, rec.at) : rec.at });
      return rec.data;
    }
    setNet({ offline: true });
    if (!opts.quiet) console.warn(`gtd: no answer to ${method} ${path} (${navigator.onLine ? 'online' : 'offline'}):`, failed);
    // A read that is not on this device, or a change: it needs a connection.
    const err = new ApiError(0, { error: method === 'GET' ? (key ? 'net.not_kept' : 'net.not_offline') : navigator.onLine ? 'net.no_answer' : 'net.offline' });
    err.what = `${method} ${path.split('?')[0]}`;
    throw err;
  }
  const back = net.offline;
  setNet({ offline: false, asOf: 0, told: false });
  if (back) window.dispatchEvent(new CustomEvent('gtd-back')); // send what waited, fetch what changed
  if (res.status === 401 && path !== '/login') {
    // The session is gone (or the user was deactivated): what the device
    // kept of their lists goes. What they still have to send stays for
    // when they sign in again.
    store.me = null;
    lastSync = 0;
    await offline.clearKept();
    window.dispatchEvent(new CustomEvent('gtd-auth'));
  }
  // 413 without a message of gtd's own is the web server in front refusing
  // the size of the request: gtd itself never answers that.
  if (res.status === 413 && !data.error) throw new ApiError(413, { error: 'net.too_large' });
  if (!res.ok) throw new ApiError(res.status, data);
  if (method === 'GET') {
    const key = keepKey(path);
    // The answer to "who am I" makes this device theirs: what another user
    // left on it goes first.
    if (key === '/me' && data.user?.id) await offline.own(data.user.id);
    const user = key === '/me' ? data.user?.id : store.me?.user?.id;
    if (key && user) {
      if (res.headers.get('X-Gtd-Keep') === 'no' || JSON.stringify(data).length > MAX_ANSWER) await offline.forget(user, key);
      else await offline.keep(user, key, data, opts.v);
    }
  }
  return data;
}

// opID makes an id for something done without a connection, so that sending
// it twice changes nothing twice (the server knows ops by their id).
function opID() {
  const abc = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';
  let t = Date.now();
  let out = '';
  for (let i = 0; i < 10; i++) { out = abc[t % 32] + out; t = Math.floor(t / 32); }
  for (const b of crypto.getRandomValues(new Uint8Array(16))) out += abc[b % 32];
  return out;
}

// What may wait for a connection (OFFLINE.md §3): marking an action done,
// and adding an action by its title to a project's plan. Everything else
// needs the server at once.
function mayWait(op) {
  if (op.type === 'transition') return op.changes?.length === 1 && op.changes[0].field === 'state' && op.changes[0].new === 'done';
  if (op.type !== 'create' || op.payload?.kind !== 'action') return false;
  return !!op.payload.project && Object.keys(op.payload).every((k) => ['kind', 'title', 'project', 'area'].includes(k));
}

let flushing = false;
let lastSync = 0;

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
    await this.queued();
    return this.me;
  },
  async login(user, password) {
    await post('/login', { user, password });
    return this.loadMe();
  },
  // Signing out removes what this device kept. If something is still
  // waiting to be sent, it says so first: Settings › Offline can remove it.
  async logout() {
    if (net.queued) throw new ApiError(0, { error: 'offline.unsent' });
    await post('/logout');
    await offline.signedOut();
    lastSync = 0; // whoever signs in next gets their own
    this.me = null;
    window.dispatchEvent(new CustomEvent('gtd-auth'));
  },

  // ---- offline: what waits to be sent, and what is fetched ahead ----

  // pending is what the lists draw as not yet sent: the actions marked done
  // and the actions added while there was no connection.
  pending: { done: new Set(), adds: [] },
  async queued() {
    const user = this.me?.user?.id;
    const q = user ? await offline.queue(user) : [];
    this.pending = {
      done: new Set(q.filter((e) => e.kind === 'op' && e.op.type === 'transition').map((e) => e.op.item)),
      adds: q.filter((e) => e.kind === 'op' && e.op.type === 'create').map((e) => ({ n: e.n, ...e.op.payload })),
    };
    setNet({ queued: q.length });
    return q;
  },
  // flush sends what waited, in order, each exactly once: the server knows
  // every one by its id. What the server refuses is taken off the queue and
  // told to the user; without a connection, or without a session, the rest
  // stays for the next try.
  async flush() {
    if (flushing || !this.me) return;
    flushing = true;
    let sent = 0;
    try {
      for (const e of await this.queued()) {
        if (e.failed) continue; // refused before: it waits for the user (Settings › Offline)
        try {
          if (e.kind === 'capture') {
            const form = new FormData();
            form.append('text', e.text || '');
            form.append('op', e.op);
            for (const [k, v] of Object.entries(e.to || {})) form.append(k, v);
            for (const f of e.files || []) form.append('file', f, f.name);
            await request('POST', '/capture', form, true);
          } else {
            await post('/ops', { space: e.space, ops: [e.op] });
          }
          sent++;
        } catch (err) {
          if (err.status === 0 || err.status === 401) break; // later
          if (e.kind === 'capture') {
            // What was captured is never dropped: it stays, with the reason.
            await offline.note({ ...e, failed: err.message });
            window.dispatchEvent(new CustomEvent('gtd-refused', { detail: { title: e.title || '', reason: err.message, stays: true } }));
            continue;
          }
          // Marking done what is done already is no failure.
          let fine = false;
          if (e.kind === 'op' && e.op.type === 'transition') {
            try { fine = (await get('/items/' + encodeURIComponent(e.op.item))).state === 'done'; } catch { /* then it is told */ }
          }
          if (!fine) window.dispatchEvent(new CustomEvent('gtd-refused', { detail: { title: e.title || '', reason: err.message } }));
        }
        await offline.dequeue(e.n);
      }
    } finally {
      flushing = false;
      await this.queued();
      if (sent) changed();
    }
  },
  // sync fetches ahead what the server says belongs on this device, so that
  // the lists and notes are there without having been opened. What is there
  // at the same version is not fetched again.
  async sync(force) {
    const user = this.me?.user?.id;
    if (!user || net.syncing || net.offline || (!force && Date.now() - lastSync < 15 * 60 * 1000)) return;
    setNet({ syncing: true });
    try {
      const plan = await get('/offline');
      const have = new Map((await offline.index(user)).map((r) => [r.path, r]));
      let bytes = [...have.values()].reduce((n, r) => n + (r.size || 0), 0);
      // What is behind the PIN is never here, also not from before it was.
      for (const id of plan.never || []) {
        await offline.forget(user, '/items/' + id);
        await offline.forget(user, '/items/' + id + '/comments');
      }
      const wanted = new Set(['/me']);
      let full = 0;
      const todo = [];
      for (const e of plan.entries) {
        const key = keepKey(e.path);
        if (!key) continue;
        wanted.add(key);
        if (!(e.v && have.get(key)?.v === e.v)) todo.push(e);
      }
      const next = async () => {
        for (let e = todo.shift(); e; e = todo.shift()) {
          if (bytes > MAX_KEPT) { full++; continue; }
          try {
            bytes += JSON.stringify(await request('GET', e.path, undefined, false, { v: e.v, quiet: true })).length;
          } catch (err) {
            if (err.status === 0) return; // the connection went: the rest another time
          }
          if (net.offline) return;
        }
      };
      await Promise.all([next(), next(), next(), next()]);
      // What is no longer part of the working set and was not looked at for
      // two weeks leaves the device.
      const old = Date.now() - 14 * 24 * 3600 * 1000;
      for (const r of have.values()) if (!wanted.has(r.path) && r.at < old) await offline.forget(user, r.path);
      if (!net.offline) {
        lastSync = Date.now();
        await offline.setMeta('sync', { at: lastSync, notes: plan.notes, actions: plan.actions, days: plan.days, max_notes: plan.max_notes, full });
      }
    } catch { /* no plan without a connection */ } finally {
      setNet({ syncing: false });
    }
  },
  // offlineInfo is what Settings shows: how much is on this device, since
  // when, what the bound left out, and what waits to be sent.
  async offlineInfo() {
    const user = this.me?.user?.id;
    const kept = user ? await offline.index(user) : [];
    return {
      count: kept.length, bytes: kept.reduce((n, r) => n + (r.size || 0), 0),
      sync: await offline.meta('sync'),
      queue: (await this.queued()).map((e) => ({ n: e.n, kind: e.kind === 'capture' ? 'capture' : e.op.type === 'create' ? 'add' : 'done', title: e.title, at: e.at, files: e.files?.length || 0, failed: e.failed || '' })),
    };
  },
  // forgetDevice removes everything this device keeps, also what waits.
  async forgetDevice() {
    await offline.clear();
    if (this.me) await offline.own(this.me.user.id);
    lastSync = 0;
    await this.queued();
  },
  // view is told by the app when another screen is shown: the age on the
  // title bar is that of what is on screen.
  view() { setNet({ asOf: 0, told: false }); },
  // ping asks the server whether it is there again.
  async ping() {
    try { await this.loadMe(); } catch { /* not yet */ }
  },
  // sendNow tries again what the server refused before (a capture is never
  // dropped by itself), and dropQueued takes one thing off the queue.
  async sendNow() {
    for (const e of await this.queued()) if (e.failed) await offline.note({ ...e, failed: '' });
    await this.flush();
  },
  async dropQueued(n) {
    await offline.dequeue(n);
    await this.queued();
    window.dispatchEvent(new CustomEvent('gtd-pending'));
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
  setCalendar: (id, patch) => request('PUT', '/me/calendars/' + encodeURIComponent(id), patch),
  next: (params) => get('/next' + query(params)),
  calendarAddress: (id, password) => post(`/me/calendars/${encodeURIComponent(id)}/address`, { password }),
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
  async attachToAppointment(ref, item, as) {
    const res = await post('/appointments/attach', { ...ref, item, as });
    changed({});
    return res;
  },
  proposeSteps: (project) => post(`/projects/${encodeURIComponent(project)}/steps`, {}),
  async addSteps(project, steps) {
    const res = await post(`/projects/${encodeURIComponent(project)}/steps`, { add: steps });
    changed(res);
    return res;
  },
  reviewPrep: (ask) => (ask ? post('/review/prep', {}) : get('/review/prep')),
  push: () => request('GET', '/push', undefined, false, { fresh: true }),
  pushOn: (subscription) => post('/push', subscription),
  pushOff: (endpoint) => post('/push/off', { endpoint }),
  pushTest: () => post('/push/test', {}),
  recent: () => request('GET', '/recent', undefined, false, { fresh: true }),
  trash: () => request('GET', '/trash', undefined, false, { fresh: true }),
  shared: () => request('GET', '/shared', undefined, false, { fresh: true }),
  stats: (days) => request('GET', '/stats' + query({ days }), undefined, false, { fresh: true }),
  undoRecent: (id) => post(`/recent/${encodeURIComponent(id)}/undo`, {}),
  done: (filter) => get('/done?' + new URLSearchParams(Object.entries(filter).filter(([, v]) => v !== '' && v != null))),
  wording: (id) => post(`/items/${encodeURIComponent(id)}/wording`, {}),
  showToAgents: (id, comment, off) => post(`/items/${encodeURIComponent(id)}/comments/${encodeURIComponent(comment)}/release`, { off: !!off }),
  async newProjectFor(id, title) {
    const res = await post(`/items/${encodeURIComponent(id)}/new-project`, { title });
    changed({});
    return res;
  },
  async projectToAgent(id, agent) {
    const res = await post(`/items/${encodeURIComponent(id)}/to-agent`, { agent });
    changed({});
    return res;
  },
  followUp: (id) => post(`/items/${encodeURIComponent(id)}/followup`, {}),
  share: (id, user, off) => post(`/items/${encodeURIComponent(id)}/share`, { user, off: !!off }),
  transcribe: (id, sha256) => post(`/items/${encodeURIComponent(id)}/transcribe`, { sha256 }),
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
  help: (doc) => get('/help' + (doc === 'intro' ? '?doc=intro' : '')),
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
  // Without a connection, what may wait (done, add) is queued and drawn as
  // not yet sent; anything else says that it needs a connection.
  async ops(space, ops, title) {
    let res;
    try {
      res = await post('/ops', { space, ops });
    } catch (e) {
      if (e.status !== 0 || !this.me || !ops.every(mayWait)) throw e;
      for (const op of ops) {
        await offline.enqueue({ user: this.me.user.id, kind: 'op', space, op: { ...op, id: opID(), via: 'offline' }, title: title || op.payload?.title || '' });
      }
      await this.queued();
      window.dispatchEvent(new CustomEvent('gtd-pending'));
      return { ops: [], queued: true };
    }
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
    }], item.title);
  },
  create(space, fields) {
    return this.ops(space, [{ type: 'create', payload: fields }]);
  },
  // extra: { topic } for a comment under a decision of an agent's work, and
  // { topic, status: 'decided' } for the verdict.
  // id, if given, is the op's id: the same entry sent again under it is
  // written once (newOpID).
  comment(item, body, extra, id) {
    return this.ops(item.space, [{ ...(id ? { id } : {}), type: 'comment', item: item.id, payload: { body, ...(extra || {}) } }]);
  },
  newOpID: () => opID(),
  // to says where it belongs, if not simply here: { link } sends it on to a
  // linked server, { space } is what Clarify will propose.
  // Without a connection the capture is kept on this device and sent later
  // (OFFLINE.md §2), with its files if they are not too large.
  async capture(text, files, to = {}) {
    let res;
    try {
      if (files && files.length) {
        const form = new FormData();
        form.append('text', text);
        for (const [k, v] of Object.entries(to)) form.append(k, v);
        for (const f of files) form.append('file', f, f.name);
        res = await request('POST', '/capture', form, true);
      } else {
        res = await post('/capture', { text, ...to });
      }
    } catch (e) {
      if (e.status !== 0 || !this.me) throw e;
      const list = [...(files || [])];
      if (list.reduce((n, f) => n + f.size, 0) > MAX_FILES) throw new ApiError(0, { error: 'offline.files_big' });
      const first = (text || '').split('\n')[0].trim();
      await offline.enqueue({ user: this.me.user.id, kind: 'capture', op: 'off-' + opID(), text, to, files: list, title: first || list[0]?.name || '' });
      await this.queued();
      return { queued: true };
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
  setOwnSpeech: async (cfg) => { store.me.speech = await put('/me/speech', cfg); },
  removeOwnSpeech: async () => { store.me.speech = await request('DELETE', '/me/speech'); },
  setAIPolicy: (space, policy) => put(`/spaces/${encodeURIComponent(space)}/ai`, { policy }),
  handOver: (id, link) => post(`/items/${encodeURIComponent(id)}/handover`, { link }),
  stepBeside: (id, where, title, link) => post(`/items/${encodeURIComponent(id)}/step`, { where, title, link: !!link }),
  carryIn: (file) => { const form = new FormData(); form.append('file', file, file.name); return request('POST', '/carry', form, true); },
  carriedAway: (id, receipt, to) => post(`/items/${encodeURIComponent(id)}/carried`, { receipt, to }),
  fits: (id, q) => get(`/items/${encodeURIComponent(id)}/fits` + query({ q })),
  take: (id, item) => post(`/items/${encodeURIComponent(id)}/take`, { item }),
  hold: (id) => post(`/items/${encodeURIComponent(id)}/hold`, {}),
  release: (id) => request('DELETE', `/items/${encodeURIComponent(id)}/hold`),
  // The page is going away (tab or browser closed): the request outlives it.
  releaseLeaving: (id) => { fetch(BASE + `/api/v1/items/${encodeURIComponent(id)}/hold`, { method: 'DELETE', credentials: 'same-origin', keepalive: true }).catch(() => {}); },
  onInbox: (id, on) => post(`/items/${encodeURIComponent(id)}/on-inbox`, { on }),
  defaultArea: (id, on) => post(`/items/${encodeURIComponent(id)}/default-area`, { on }),
  mergeArea: (id, into) => post(`/items/${encodeURIComponent(id)}/merge`, { into }),
  projectAround: (id) => post(`/items/${encodeURIComponent(id)}/project`, {}),
  delegate: (id, to) => post(`/items/${encodeURIComponent(id)}/delegate`, { to }),
  askAI: (id, question) => post(`/items/${encodeURIComponent(id)}/ai`, { question }),
  takeBack: (id, note) => post(`/items/${encodeURIComponent(id)}/takeback`, { note }).then(() => true),
  joinable: (id, q) => get(`/items/${encodeURIComponent(id)}/joinable` + query({ q })),
  join: (id, item) => post(`/items/${encodeURIComponent(id)}/join`, { item }),
  unjoin: (id) => post(`/items/${encodeURIComponent(id)}/unjoin`, {}).then(() => true),
  closeWith: (id, on) => post(`/items/${encodeURIComponent(id)}/close-with`, { on }),
  handBackLink: (id, why) => post(`/items/${encodeURIComponent(id)}/handback`, { why }),
  moveItem: (id, space, confirm) => post(`/items/${encodeURIComponent(id)}/move`, { space, confirm: !!confirm }),
  stopReview: () => request('DELETE', '/wizard/review'),
  tokens: () => get('/me/tokens'),
  addToken: (label, scope, local, area) => post('/me/tokens', { label, scopes: [scope || 'capture'], local: !!local && scope === 'mcp', area: area || '' }),
  setTokenLocal: (id, local) => put('/me/tokens/' + encodeURIComponent(id), { local }),
  setTerms: (space, terms, tier) => put(`/spaces/${encodeURIComponent(space)}/terms`, { terms, tier }),
  setLinkWeb: (name, web) => put('/me/links/' + encodeURIComponent(name), { web }),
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
  adminRepair: (space, dry) => post(`/admin/spaces/${encodeURIComponent(space)}/repair`, { dry_run: !!dry }),
  adminDissolve: (space, into, dry) => post(`/admin/spaces/${encodeURIComponent(space)}/dissolve`, { into, dry_run: !!dry }),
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
