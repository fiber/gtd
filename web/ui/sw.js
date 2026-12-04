// The service worker (OFFLINE.md §5). It keeps the app itself on the device,
// so that gtd opens without a connection, and nothing else: no answer of
// the API ever goes through its cache. What the user's lists and notes
// looked like is kept by store.js (offline.js, IndexedDB), one data layer.
//
// The server writes two things into this file when it serves it: the build
// (one name for the set of files of that server binary) and the list of
// those files. So this file's own text changes with every build, and the
// browser installs the new worker.
//
// One build, one cache. The shell of a build asks for its scripts and styles
// under ui/<build>/, and this worker answers such a request from that
// build's cache first: a page never gets a module of another build, online
// or offline. The shell itself comes from the network when there is one, so
// a new build is picked up at the next load; the old cache goes when the new
// worker takes over.
const BUILD = "__BUILD__";
const FILES = "__FILES__";
const CACHE = 'gtd-' + BUILD;
const SCOPE = new URL(self.registration.scope).pathname; // "/gtd/"
const SHELL = SCOPE;

self.addEventListener('install', (e) => {
  e.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    // The shell must be this build's, or a restart mid-way would mix two.
    const shell = await fetch(SHELL, { cache: 'reload', credentials: 'same-origin' });
    if (!shell.ok || !(await shell.clone().text()).includes('ui/' + BUILD + '/')) throw new Error('gtd: the shell is of another build');
    await cache.put(SHELL, shell);
    await cache.addAll(FILES.map((f) => new Request(SCOPE + 'ui/' + BUILD + f, { cache: 'reload' })));
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const name of await caches.keys()) {
      if (name.startsWith('gtd-') && name !== CACHE) await caches.delete(name);
    }
    await self.clients.claim();
  })());
});

// kept answers a request from this build's cache.
async function kept(key) {
  return (await caches.open(CACHE)).match(key);
}

self.addEventListener('fetch', (e) => {
  const req = e.request;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin || !url.pathname.startsWith(SCOPE)) return;
  const path = '/' + url.pathname.slice(SCOPE.length);
  if (req.method === 'POST' && path === '/share') {
    e.respondWith(share(req));
    return;
  }
  // Everything else that is not a plain read, and all of the API, goes to
  // the server untouched.
  if (req.method !== 'GET' || path.startsWith('/api/') || path === '/mcp' || path === '/sw.js') return;
  if (path.startsWith('/ui/' + BUILD + '/')) {
    // A file of this build never changes.
    e.respondWith(kept(req.url).then((hit) => hit || fetch(req)));
    return;
  }
  if (path.startsWith('/ui/')) {
    // The manifest, the icons, a file asked for without a build, a file of
    // another build: the server's, and without a connection this build's.
    const plain = path.replace(/^\/ui\/[0-9a-f]{12}\//, '/ui/');
    e.respondWith(fetch(req).catch(() => kept(SCOPE + 'ui/' + BUILD + plain.slice(3)).then((hit) => hit || Response.error())));
    return;
  }
  if (req.mode === 'navigate') {
    // Every page of the app is the same shell. Fresh when there is a
    // connection; this build's when there is none, or when a gateway in
    // front answers that it cannot reach the server (502 to 504).
    e.respondWith(fetch(req).then(
      (res) => (res.status >= 502 && res.status <= 504 ? kept(SHELL).then((hit) => hit || res) : res),
      () => kept(SHELL).then((hit) => hit || Response.error()),
    ));
  }
});

// What the phone shares into gtd (OFFLINE.md §6). With a connection the
// server takes it as always. Without one it goes into the queue of things
// to send (the same one offline.js fills and empties), and the app opens.
async function share(req) {
  const copy = req.clone();
  try {
    return await fetch(req);
  } catch {
    try {
      const form = await copy.formData();
      const db = await openDB();
      const who = await one(db.transaction('meta').objectStore('meta').get('who'));
      if (!who?.user) return Response.redirect(SCOPE, 303);
      const lines = [];
      for (const k of ['title', 'text', 'url']) {
        const v = (form.get(k) || '').toString().trim();
        if (v && !lines.join('\n').includes(v)) lines.push(v);
      }
      const files = form.getAll('file').filter((f) => f instanceof File && f.size > 0);
      const id = [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
      await one(db.transaction('queue', 'readwrite').objectStore('queue')
        .add({ user: who.user, kind: 'capture', op: 'off-' + id, text: lines.join('\n'), to: {}, files, title: lines[0] || files[0]?.name || '', at: Date.now() }));
      return Response.redirect(SCOPE + 'inbox?shared=queued', 303);
    } catch {
      return Response.redirect(SCOPE + '?shared=0', 303);
    }
  }
}

// A notice from the server (web/push.go): shown as it comes. A tap opens
// what it is about, in the window that is open if there is one.
self.addEventListener('push', (e) => {
  let d = {};
  try { d = e.data.json(); } catch { /* an empty push still has to show something */ }
  e.waitUntil(self.registration.showNotification(d.title || 'gtd', {
    body: d.body || '', tag: d.tag || undefined, data: { url: d.url || '' }, icon: SCOPE + 'ui/icon-192.png', badge: SCOPE + 'ui/icon-192.png',
  }));
});
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = SCOPE + ((e.notification.data && e.notification.data.url) || '');
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(async (list) => {
    const open = list.find((c) => new URL(c.url).pathname.startsWith(SCOPE));
    if (!open) return self.clients.openWindow(url);
    await open.focus();
    return open.navigate ? open.navigate(url).catch(() => {}) : undefined;
  }));
});

// The same database as offline.js opens (its name and stores are repeated
// here: a classic worker cannot import that module).
function openDB() {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open('gtd-offline', 1);
    open.onupgradeneeded = () => {
      const db = open.result;
      db.createObjectStore('kept', { keyPath: 'key' });
      db.createObjectStore('queue', { keyPath: 'n', autoIncrement: true });
      db.createObjectStore('meta', { keyPath: 'key' });
    };
    open.onsuccess = () => resolve(open.result);
    open.onerror = () => reject(open.error);
  });
}
const one = (req) => new Promise((resolve, reject) => { req.onsuccess = () => resolve(req.result); req.onerror = () => reject(req.error); });
