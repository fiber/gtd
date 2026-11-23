// offline.js: what this device keeps (OFFLINE.md §1–§3), in IndexedDB.
//
//   kept   the last answer to a request of the user's lists and items, by
//          user and request, with the time it was fetched;
//   queue  what the user did without a connection and that is still to be
//          sent: captures, and the few ops that may wait (done, add);
//   meta   who was signed in last, so that the app can open offline.
//
// It holds no GTD rules and decides nothing: store.js asks the server, keeps
// what it answered, and shows the kept answer when the server cannot be
// reached. What may be kept at all is the server's word (it marks what must
// never be on a device) and store.js's list of requests.
//
// Everything here fails soft: a browser without IndexedDB (private mode)
// simply keeps nothing.

const DB = 'gtd-offline';
let opening;

function open() {
  opening ||= new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => {
      const db = req.result;
      db.createObjectStore('kept', { keyPath: 'key' });
      db.createObjectStore('queue', { keyPath: 'n', autoIncrement: true });
      db.createObjectStore('meta', { keyPath: 'key' });
    };
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
  return opening;
}

const done = (req) => new Promise((resolve, reject) => { req.onsuccess = () => resolve(req.result); req.onerror = () => reject(req.error); });

async function run(name, mode, f) {
  try {
    const db = await open();
    return await f(db.transaction(name, mode).objectStore(name));
  } catch (e) {
    console.warn('gtd: offline store:', e);
    return undefined;
  }
}

const keyOf = (user, path) => user + '\n' + path;
const sizeOf = (data) => { try { return JSON.stringify(data).length; } catch { return 0; } };

export const offline = {
  // ---- who ----
  who: () => run('meta', 'readonly', (s) => done(s.get('who'))),
  // own makes the device this user's: what another user left is removed.
  async own(user) {
    const before = await this.who();
    if (before?.user && before.user !== user) await this.clearKept();
    await run('meta', 'readwrite', (s) => done(s.put({ key: 'who', user })));
  },

  meta: async (key) => (await run('meta', 'readonly', (s) => done(s.get(key))))?.value,
  setMeta: (key, value) => run('meta', 'readwrite', (s) => done(s.put({ key, value }))),

  // ---- kept answers ----
  keep: (user, path, data, v) => run('kept', 'readwrite', (s) => done(s.put({ key: keyOf(user, path), user, path, at: Date.now(), size: sizeOf(data), v: v || '', data }))),
  kept: (user, path) => run('kept', 'readonly', (s) => done(s.get(keyOf(user, path)))),
  forget: (user, path) => run('kept', 'readwrite', (s) => done(s.delete(keyOf(user, path)))),
  // index lists what is kept for a user, without the answers themselves.
  async index(user) {
    const all = (await run('kept', 'readonly', (s) => done(s.getAll()))) || [];
    return all.filter((r) => r.user === user).map(({ path, at, size, v }) => ({ path, at, size, v }));
  },
  clearKept: () => run('kept', 'readwrite', (s) => done(s.clear())),

  // ---- the queue ----
  enqueue: (entry) => run('queue', 'readwrite', (s) => done(s.add({ ...entry, at: Date.now() }))),
  async queue(user) {
    const all = (await run('queue', 'readonly', (s) => done(s.getAll()))) || [];
    return all.filter((q) => q.user === user);
  },
  dequeue: (n) => run('queue', 'readwrite', (s) => done(s.delete(n))),
  note: (entry) => run('queue', 'readwrite', (s) => done(s.put(entry))),

  // signedOut removes what the device kept for reading and who it was. The
  // queue is empty then (the app asks first); what another user of this
  // browser still has to send is theirs and stays.
  async signedOut() {
    await this.clearKept();
    await run('meta', 'readwrite', (s) => done(s.clear()));
  },
  // clear removes everything this device keeps, when the user says so.
  async clear() {
    await this.clearKept();
    await run('queue', 'readwrite', (s) => done(s.clear()));
    await run('meta', 'readwrite', (s) => done(s.clear()));
  },
};
