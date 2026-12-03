// Watching a thread for an answer: "tell me when someone answers here".
// The user asks for it on an item's page; from then on this browser tab
// looks at that thread now and then, on whatever page of gtd it is, and when
// a line of somebody else arrives it says so once: as a notification of the
// browser, if the user allowed those, and as a line in the page. Then the
// watch is over. It lasts as long as the tab: nothing is stored on the server
// and nothing is sent to a push service.
import { store, net } from './store.js';
import { t } from './i18n.js';
import { toast, go } from './widgets.js';

const KEY = 'gtd.watch';
const EVERY = 15000;

function load() {
  try { return JSON.parse(sessionStorage.getItem(KEY) || '[]'); } catch { return []; }
}
function save(list) {
  try { sessionStorage.setItem(KEY, JSON.stringify(list)); } catch { /* private browsing: it lasts until the page is left */ }
  kept = list;
  window.dispatchEvent(new CustomEvent('gtd-watch'));
}
let kept = load();
let timer = null;

// lines of others, in the order of the thread
const others = (comments) => (comments || []).filter((c) => !c.deleted && (c.from || c.agent || c.author !== store.me?.user?.id));
const lastOf = (comments) => others(comments).at(-1)?.id || '';

export const watching = (id) => kept.some((w) => w.id === id);

export async function watch(item, comments) {
  // Asked on a click, as browsers want it. Without permission the line in
  // the page still comes.
  if ('Notification' in window && Notification.permission === 'default') {
    try { await Notification.requestPermission(); } catch { /* an old browser */ }
  }
  save([...kept.filter((w) => w.id !== item.id), { id: item.id, title: item.title, last: lastOf(comments) }]);
  run();
  return 'Notification' in window && Notification.permission === 'granted';
}

export function unwatch(id) {
  save(kept.filter((w) => w.id !== id));
}

async function look() {
  if (!store.me || net.offline) return;
  for (const w of [...kept]) {
    let comments;
    try { comments = await store.comments(w.id); } catch { continue; }
    const theirs = others(comments);
    const at = theirs.findIndex((c) => c.id === w.last);
    const fresh = w.last && at < 0 ? theirs.slice(-1) : theirs.slice(at + 1);
    if (!fresh.length) continue;
    unwatch(w.id);
    const c = fresh[0];
    const who = c.agent || c.from || c.author_name || '';
    const said = (c.body || '').trim().split('\n')[0].slice(0, 160);
    const open = () => { window.focus(); go('/i/' + w.id); };
    toast(t('watch.answered', { name: who, title: w.title }), false, { label: t('grow.open'), run: open });
    if ('Notification' in window && Notification.permission === 'granted') {
      try {
        const n = new Notification(t('watch.answered', { name: who, title: w.title }), { body: said, tag: 'gtd-' + w.id });
        n.onclick = () => { open(); n.close(); };
      } catch { /* a browser that wants a service worker for this: the line in the page is there */ }
    }
  }
  if (!kept.length) stop();
}

function run() {
  if (!timer && kept.length) timer = setInterval(look, EVERY);
}
function stop() {
  clearInterval(timer);
  timer = null;
}
run();
