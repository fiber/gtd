// The app shell: login gate, client-side routing, navigation, keyboard, toast,
// and the "next action?" prompt. The server returns the same shell for every
// UI route.
import { LitElement, html, nothing } from 'lit';
import { store, net } from './store.js';
import { loadLanguage, t, fmtClock } from './i18n.js';
import { go, toast, icon, rel, appPath, privacy, pastedFiles, fileChips, logo } from './widgets.js';
import { BASE } from './store.js';
import './capture.js';
import './inbox.js';
import './wizard.js';
import './engage.js';
import './projects.js';
import './item.js';
import './board.js';
import './admin.js';
import './done.js';
import './recent.js';
import './trash.js';
import './stats.js';
import './shared.js';
import './push.js';
import './more.js';
import './people.js';
import './ask.js';
import './notestruct.js';
import './watch.js';
import './agents.js';
import './calendar.js';
import './offlineui.js';
import { newNote } from './notes.js';

// The order follows use, not the method's five steps. Every day: collect,
// decide, do, and look things up (Capture, Inbox, Engage, Notes, Search).
// Then what is looked at to plan: Calendar, Projects, People. Then what is
// visited now and then: Agents, Review, Board. Areas are reached from
// Projects. On a phone the first five are the bar; the rest is under More.
const BAR = 5;
const NAV = [
  ['/', 'nav.capture', 'capture'], ['/inbox', 'nav.inbox', 'inbox'], ['/engage', 'nav.engage', 'engage'], ['/notes', 'nav.notes', 'notes'], ['/search', 'nav.search', 'search'],
  ['/calendar', 'nav.calendar', 'calendar'], ['/projects', 'nav.projects', 'projects'], ['/people', 'nav.people', 'people'], ['/agents', 'nav.agents', 'agents'],
  ['/review', 'nav.review', 'review'], ['/board', 'nav.board', 'board'],
  ['/settings', 'nav.settings', 'settings'],
];

// The server's own accent colour, if it has one: set on the page as a whole.
// Writing on it is dark or light, whichever reads better on that colour.
function setAccent(look) {
  const root = document.documentElement;
  const c = look?.accent;
  if (!c) { delete root.dataset.accent; return; }
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(c.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  const light = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  root.style.setProperty('--accent-own', c);
  root.style.setProperty('--on-accent-own', light > 0.4 ? '#0d1014' : '#ffffff');
  root.dataset.accent = '1';
}

// barStyle is the title bar in the server's own colours, if it has any.
function barStyle(look) {
  const out = [];
  if (look?.bar) out.push('--ink:' + look.bar);
  if (look?.text) out.push('--on-ink:' + look.text, '--on-ink-muted:color-mix(in srgb, ' + look.text + ' 70%, transparent)');
  if (look?.brand) out.push('--brand-ink:' + look.brand);
  return out.join(';');
}

class App extends LitElement {
  static properties = {
    path: { state: true }, ready: { state: true }, inbox: { state: true }, agentsWaiting: { state: true },
    next: { state: true }, toastMsg: { state: true }, prompt: { state: true }, menu: { state: true }, zen: { state: true }, theme: { state: true }, private: { state: true }, quick: { state: true },
  };

  createRenderRoot() { return this; }

  constructor() {
    super();
    this.path = this.where();
    this.ready = false;
    this.inbox = 0;
    this.theme = window.gtdTheme();
    this.private = privacy.on;
  }

  // speak opens Capture and starts recording there: the microphone in the
  // title bar.
  async speak() {
    if (this.path !== '/') go('/');
    for (let i = 0; i < 20 && !this.querySelector('gtd-capture'); i++) await new Promise((r) => setTimeout(r, 25));
    this.querySelector('gtd-capture')?.startVoice();
  }

  async connectedCallback() {
    super.connectedCallback();
    // The app restores scroll positions itself: the browser would try before the list is there.
    history.scrollRestoration = 'manual';
    window.addEventListener('popstate', () => { this.path = this.where(); this.menu = false; this.scrollBack(history.state?.scroll || 0); });
    window.addEventListener('gtd-auth', () => this.requestUpdate());
    // What makes the app installable on a phone ("Add to home screen").
    navigator.serviceWorker?.register(BASE + '/sw.js', { scope: BASE + '/' }).catch(() => {});
    document.addEventListener('fullscreenchange', () => { this.zen = !!document.fullscreenElement; });
    window.addEventListener('gtd-changed', (e) => this.onChanged(e.detail));
    window.addEventListener('gtd-toast', (e) => this.showToast(e.detail));
    document.addEventListener('click', (e) => this.onClick(e));
    document.addEventListener('keydown', (e) => this.onKey(e));
    // Offline (OFFLINE.md): the title bar says when there is no connection
    // and how much waits to be sent; when the server is back, what waited is
    // sent and the lists are fetched again.
    window.addEventListener('gtd-net', () => this.requestUpdate());
    window.addEventListener('gtd-back', () => this.catchUp());
    window.addEventListener('online', () => store.ping());
    document.addEventListener('visibilitychange', () => { if (!document.hidden && store.me && net.offline) store.ping(); });
    window.addEventListener('gtd-refused', (e) => toast(t(e.detail.stays ? 'offline.refused_kept' : 'offline.refused', { title: e.detail.title, reason: t(e.detail.reason) }), true));
    setInterval(() => { if (store.me && (net.offline || net.queued)) store.ping().then(() => store.flush()); }, 60000);
    try {
      await store.loadMe();
    } catch (e) { this.noAccess = e.message === 'login.no_access'; this.noAccessName = e.field || ''; /* else: not logged in */ }
    this.nameTab();
    await loadLanguage(store.me ? store.me.lang : (navigator.language || 'en').startsWith('de') ? 'de' : 'en');
    this.ready = true;
    if (store.me) this.count();
    this.upNext();
    setInterval(() => this.upNext(), 5 * 60000);
    setInterval(() => { if (this.next) this.requestUpdate(); }, 30000); // the minutes left
    document.addEventListener('visibilitychange', () => { if (!document.hidden) this.upNext(); });
    if (store.me && !net.offline) this.catchUp(true);
    // Arriving from the phone's share sheet: say what became of it.
    const shared = new URLSearchParams(location.search).get('shared');
    if (shared) {
      history.replaceState(history.state, '', location.pathname);
      if (shared === 'queued') toast(t('offline.captured'));
      else toast(t(shared === '1' ? 'share.done' : 'share.failed'), shared !== '1');
    }
  }

  // scrollBack puts the page where it was when the user left it, once the
  // screen has loaded enough to be that long. A new screen starts at the top.
  scrollBack(y) {
    clearInterval(this._scroll);
    if (!y) { window.scrollTo(0, 0); return; }
    let tries = 0;
    this._scroll = setInterval(() => {
      const ready = document.documentElement.scrollHeight >= y + window.innerHeight;
      if (ready || ++tries > 30) {
        clearInterval(this._scroll);
        window.scrollTo(0, y);
      }
    }, 50);
  }

  // Internal links navigate without a page load. This includes the item
  // chips inside server-rendered Markdown.
  onClick(e) {
    const a = e.target.closest?.('a[href]');
    if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || a.target || a.hasAttribute('download')) return;
    // Only links into the app itself, below its base path.
    if (a.origin !== location.origin || !a.pathname.startsWith(BASE + '/')) return;
    const path = a.pathname.slice(BASE.length);
    if (path.startsWith('/api/') || path.startsWith('/ui/')) return;
    e.preventDefault();
    go(path + a.search);
  }

  // Quick capture: a box over whatever is on screen. What was there stays as
  // it is, a half-typed field included, and gets the focus back.
  openQuick() {
    if (this.quick) return;
    this._before = document.activeElement;
    this.quick = { text: '', busy: false, files: [] };
    this.updateComplete.then(() => this.querySelector('.quick textarea')?.focus());
  }

  closeQuick() {
    this.quick = null;
    const el = this._before;
    this._before = null;
    this.updateComplete.then(() => { if (el?.isConnected) el.focus(); });
  }

  async saveQuick() {
    const q = this.quick;
    if (!q || q.busy || (!q.text.trim() && !q.files.length)) return;
    q.busy = true;
    try {
      const made = await store.capture(q.text, q.files);
      this.closeQuick();
      toast(t(made.queued ? 'offline.captured' : 'capture.done'));
    } catch (e) {
      q.busy = false;
      toast(t(e.message), true);
    }
  }

  // A pasted or dropped image or file is attached to the quick capture.
  quickFiles(e, data) {
    const files = pastedFiles(data);
    if (!files.length || !this.quick) return;
    e.preventDefault();
    this.quick.files = [...this.quick.files, ...files];
    this.requestUpdate();
  }

  onQuickKey(e) {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); this.closeQuick(); }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); this.saveQuick(); }
  }

  onKey(e) {
    // Ctrl+N, on every page and also while typing: quick capture. Browsers
    // on Windows and Linux keep Ctrl+N for "new window", so Alt+N does the
    // same there.
    if (store.me && e.code === 'KeyN' && !e.metaKey && !e.shiftKey && e.ctrlKey !== e.altKey) {
      e.preventDefault();
      this.openQuick();
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey || !store.me) return;
    const el = e.target;
    if (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName)) {
      if (e.key === 'Escape') el.blur();
      return;
    }
    const rows = [...this.querySelectorAll('main .row')];
    const at = rows.indexOf(document.activeElement);
    switch (e.key) {
      case 'c': go('/'); break;
      case '/': go('/search'); break;
      case 'e': go('/engage'); break;
      case 'n': newNote().catch((err) => toast(t(err.message), true)); break;
      case 'f': this.toggleZen(); break;
      case 'u': go('/recent'); break;
      case 'j': rows[Math.min(at + 1, rows.length - 1)]?.focus(); break;
      case 'k': rows[Math.max(at - 1, 0)]?.focus(); break;
      case 'x': rows[at]?.querySelector('[data-done]')?.click(); break;
      case 'Enter': if (at >= 0 && el === rows[at]) rows[at].querySelector('a')?.click(); break;
      default: return;
    }
    e.preventDefault();
  }

  // Full screen: the browser's own full screen, so that tabs, address bar and
  // the desktop are out of sight. The app's bar stays.
  toggleZen() {
    this.menu = false;
    try {
      if (document.fullscreenElement) document.exitFullscreen?.();
      else document.documentElement.requestFullscreen?.().catch(() => {});
    } catch { /* not available on this device */ }
  }

  // Light, dark, as the system has it: each has its own icon, so that the
  // third is not mistaken for one of the others.
  cycleTheme() {
    const next = { light: 'dark', dark: 'system', system: 'light' }[this.theme] || 'light';
    this.theme = window.gtdTheme(next);
  }

  // What the calendar says comes next, for the title bar. Asked for again
  // every five minutes and when the window is looked at again; the minutes
  // left are counted here from the times the server gave.
  async upNext() {
    if (!store.me || net.offline) return;
    let tz = '';
    try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ''; } catch { /* the server's zone then */ }
    try { this.next = await store.next({ tz }); } catch { this.next = null; }
  }

  nextChip() {
    const n = this.next;
    if (!n || !n.feeds) return nothing;
    const now = Date.now();
    const live = (e) => e && new Date(e.end) > now;
    const busy = live(n.busy) ? n.busy : null;
    const next = n.next && new Date(n.next.start) > now ? n.next : null;
    if (n.next && !next && !this._nextAsked) { this._nextAsked = true; this.upNext().then(() => { this._nextAsked = false; }); } // it has begun: ask what is next now
    const sameDay = (iso) => new Date(iso).toDateString() === new Date(now).toDateString();
    const left = (iso) => {
      const min = Math.max(1, Math.round((new Date(iso) - now) / 60000));
      const h = Math.floor(min / 60), m = min % 60;
      return h ? (m ? t('next.hm', { h, m }) : t('next.hours', { h })) : t('next.min', { n: min });
    };
    const name = (e) => (this.private ? '' : ' ' + (e.title || t('day.untitled')));
    let lead, short = '', rest = '', soon = false, join = ''; // short: what a narrow title bar has room for
    if (busy) {
      lead = t('next.until', { time: fmtClock(busy.end) });
      rest = name(busy).trim();
      if (next && sameDay(next.start)) rest += (rest ? ' · ' : '') + t('next.then', { time: fmtClock(next.start) }) + name(next);
      join = busy.join || '';
    } else if (next && sameDay(next.start)) {
      lead = t('next.free', { time: left(next.start) });
      short = left(next.start);
      rest = fmtClock(next.start) + name(next);
      soon = new Date(next.start) - now < 10 * 60000;
      if (soon) join = next.join || '';
    } else {
      lead = t('next.none');
      if (next) rest = t('next.tomorrow', { time: fmtClock(next.start) }) + name(next);
    }
    return html`
      <span class="upnext ${busy ? 'busy' : ''} ${soon ? 'soon' : ''} ${busy || next && sameDay(next.start) ? '' : 'idle'}">
        <a href="calendar" title=${t('next.hint')}><b class="long">${lead}</b><b class="short">${short || lead}</b>${rest ? html`<span class="rest">${rest}</span>` : nothing}</a>
        ${join && !this.private ? html`<a class="join" href=${join} target="_blank" rel="noopener">${t('day.join')}</a>` : nothing}
      </span>`;
  }

  async count() {
    try {
      const inbox = await store.inbox();
      this.inbox = inbox.captures.length + inbox.notifications.length;
      this.agentsWaiting = (await store.agents()).waiting; // agents that need the user
    } catch { /* shown elsewhere */ }
  }

  onChanged(detail) {
    this.count();
    const p = detail?.prompts?.[0];
    if (p) this.prompt = { ...p, text: '' };
  }

  showToast(detail) {
    this.toastMsg = detail;
    clearTimeout(this._toast);
    this._toast = setTimeout(() => { this.toastMsg = null; }, detail.isError || detail.action ? 7000 : 1800);
  }

  async toastAction() {
    const action = this.toastMsg.action;
    this.toastMsg = null;
    try {
      await action.run();
    } catch (e) {
      toast(t(e.message), true);
    }
  }

  async onLogin() {
    await loadLanguage(store.me.lang);
    this.nameTab();
    this.count();
    this.upNext();
    this.requestUpdate();
    // What was captured before the session ended is still here: say so, and send it.
    if (net.queued) toast(t('offline.sending', { n: net.queued }));
    this.catchUp(true);
  }

  // catchUp sends what waited and fetches what belongs on this device. first:
  // at app start and after signing in, where the screen has just loaded.
  async catchUp(first) {
    await store.flush();
    if (!first) window.dispatchEvent(new CustomEvent('gtd-changed', { detail: {} })); // the screen shows what is now
    store.sync(!first);
  }

  willUpdate(changed) {
    if (changed.has('path') && changed.get('path') !== undefined) store.view(); // the age shown is that of this screen
  }

  // netBar is the quiet line that says that there is no connection, how old
  // what is shown is, and how much waits to be sent.
  netBar() {
    if (!net.offline && !net.queued) return nothing;
    const at = net.asOf ? new Date(net.asOf) : null;
    const today = at && at.toDateString() === new Date().toDateString();
    const time = at ? (today ? '' : at.toLocaleDateString(undefined, { day: 'numeric', month: 'short' }) + ' ') + at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : '';
    return html`<a class="netbar ${net.offline ? 'off' : ''}" href="settings" role="status">
      ${net.offline ? html`<span class="net-off">${t('offline.bar')}</span>` : nothing}
      ${net.offline && at ? html`<span>${t('offline.as_of', { time })}</span>` : nothing}
      ${net.queued ? html`<span class="net-queue">${t(net.queued === 1 ? 'offline.waiting_one' : 'offline.waiting', { n: net.queued })}</span>` : nothing}</a>`;
  }

  where() {
    return appPath();
  }

  view() {
    const p = this.path;
    const q = new URLSearchParams(location.search);
    let m;
    if (p === '/') return html`<gtd-capture></gtd-capture>`;
    if (p === '/inbox') return html`<gtd-inbox></gtd-inbox>`;
    if (p === '/clarify') return html`<gtd-clarify .item=${q.get('item') || ''}></gtd-clarify>`;
    if ((m = p.match(/^\/process\/([^/]+)$/))) return html`<gtd-process .item=${m[1]}></gtd-process>`;
    if (p === '/engage') return html`<gtd-engage></gtd-engage>`;
    if (p === '/people') return html`<gtd-people></gtd-people>`;
    if ((m = p.match(/^\/people\/([^/]+)$/))) return html`<gtd-person .name=${decodeURIComponent(m[1])}></gtd-person>`;
    if (p === '/projects') return html`<gtd-projects></gtd-projects>`;
    if ((m = p.match(/^\/p\/([^/]+)$/))) return html`<gtd-plan .project=${m[1]}></gtd-plan>`;
    if ((m = p.match(/^\/i\/([^/]+)$/))) return html`<gtd-note .itemId=${m[1]}></gtd-note>`;
    if (p === '/notes') return html`<gtd-notes></gtd-notes>`;
    if (p === '/notes/map') return html`<gtd-notes-map></gtd-notes-map>`;
    if (p === '/notes/links') return html`<gtd-notes-links></gtd-notes-links>`;
    if (p === '/notes/thin') return html`<gtd-notes-thin></gtd-notes-thin>`;
    if (p === '/review') return html`<gtd-review></gtd-review>`;
    if (p === '/done') return html`<gtd-done></gtd-done>`;
    if (p === '/recent') return html`<gtd-recent></gtd-recent>`;
    if (p === '/agents') return html`<gtd-agents></gtd-agents>`;
    if (p === '/trash') return html`<gtd-trash></gtd-trash>`;
    if (p === '/stats') return html`<gtd-stats></gtd-stats>`;
    if (p === '/shared') return html`<gtd-shared></gtd-shared>`;
    if (p === '/sweep') return html`<gtd-sweep></gtd-sweep>`;
    if (p === '/help') return html`<gtd-help></gtd-help>`;
    if (p === '/board') return html`<gtd-board></gtd-board>`;
    if (p === '/calendar') return html`<gtd-calendar></gtd-calendar>`;
    if (p === '/areas') return html`<gtd-areas></gtd-areas>`;
    if (p === '/search') return html`<gtd-search></gtd-search>`;
    if (p === '/settings') return html`<gtd-settings></gtd-settings>`;
    if (p === '/admin') return html`<gtd-admin></gtd-admin>`;
    return html`<p class="empty">${t('app.not_found')}</p>`;
  }

  // The prompt after completing a project's last open action (SPEC §5.3).
  async answerPrompt(kind) {
    const p = this.prompt;
    this.prompt = null;
    try {
      if (kind === 'add' && p.text.trim()) {
        await store.create(p.space, { kind: 'action', title: p.text.trim(), project: p.project });
      } else if (kind === 'complete') {
        await store.ops(p.space, [{ type: 'transition', item: p.project, base_rev: p.rev, changes: [{ field: 'state', new: 'done' }] }]);
      }
    } catch (e) {
      toast(t(e.message), true);
    }
  }

  // The browser's tab says which server this is, once signed in: "gtd – work".
  nameTab() {
    const name = store.me?.server || '';
    document.title = name && name.toLowerCase() !== 'gtd' ? `gtd – ${name}` : 'gtd';
  }

  render() {
    if (!this.ready) return nothing;
    if (!store.me && this.noAccess) return html`<main class="no-access"><h1>gtd</h1><p class="notice">${t('login.no_access')}</p>
      ${this.noAccessName ? html`<p><small>${t('login.no_access_name', { name: this.noAccessName })}</small></p>` : nothing}</main>`;
    if (!store.me) return html`<gtd-login @login=${() => this.onLogin()}></gtd-login>`;
    const active = (href) => (href === '/' ? this.path === '/' : this.path.startsWith(href));
    const item = ([href, key, name]) => html`
      <a href=${rel(href)} class="nav-item ${active(href) ? 'on' : ''}">
        ${icon[name]}<span class="text">${t(key)}</span>
        ${href === '/inbox' && this.inbox ? html`<span class="count">${this.inbox}</span>` : nothing}
        ${href === '/agents' && this.agentsWaiting ? html`<span class="count" title=${t('agents.group.needs_you')}>${this.agentsWaiting}</span>` : nothing}
      </a>`;
    return html`
      ${setAccent(store.me.look)}<nav style=${barStyle(store.me.look)}>
        <a class="brand" href="./" title=${store.me.server || ''}>${logo(26)}gtd${store.me.look?.bar && store.me.server ? html`<span class="server">${store.me.server}</span>` : nothing}</a>
        ${(store.me.switch || []).map((sw) => html`<a class="switch" href=${sw.url} title=${t('links.switch', { name: sw.name })}>⇄ ${sw.name}${sw.next ? html`<span class="n" title=${t('flags.link_next', { name: sw.name })}>${sw.next}</span>` : nothing}${sw.inbox ? html`<span class="n in" title=${t('flags.link_inbox_only', { name: sw.name })}>${sw.inbox}</span>` : nothing}</a>`)}
        ${NAV.slice(0, BAR).map(item)}
        ${navigator.mediaDevices?.getUserMedia && window.MediaRecorder ? html`<button class="nav-item tool speak" title=${t('capture.voice_hint')} aria-label=${t('capture.voice_start')}
          @click=${() => this.speak()}>${icon.mic}</button>` : nothing}
        <div class="nav-more ${this.menu ? 'open' : ''}">
          ${NAV.slice(BAR, -1).map(item)}
          <span class="nav-gap"></span>
          ${this.nextChip()}
          <a class="nav-item tool ${active('/recent') ? 'on' : ''}" href="recent" title=${t('recent.hint')}>${icon.undo}<span class="text">${t('recent.title')}</span></a>
          <a class="nav-item tool ${active('/trash') ? 'on' : ''}" href="trash" title=${t('trash.hint')}>${icon.trash}<span class="text">${t('trash.title')}</span></a>
          <a class="nav-item tool ${active('/help') ? 'on' : ''}" href="help" title=${t('nav.help')}>${icon.help}<span class="text">${t('nav.help')}</span></a>
          <button class="nav-item tool privacy ${this.private ? 'on' : ''}" title=${t('capture.private_hint')} aria-pressed=${this.private}
            @click=${() => { this.private = !this.private; privacy.set(this.private); }}>
            ${this.private ? icon.eyeoff : icon.eye}<span class="text">${t('capture.private')}</span></button>
          <button class="nav-item tool" title=${t('nav.theme') + ': ' + t('theme.' + this.theme)} @click=${() => this.cycleTheme()}>
            ${this.theme === 'dark' ? icon.moon : this.theme === 'system' ? icon.auto : icon.sun}<span class="text">${t('nav.theme')}: ${t('theme.' + this.theme)}</span></button>
          <button class="nav-item tool ${this.zen ? 'on' : ''}" title=${t('nav.fullscreen')} @click=${() => this.toggleZen()}>
            ${icon.expand}<span class="text">${t('nav.fullscreen')}</span></button>
          <a class="nav-item tool ${active('/settings') ? 'on' : ''}" href="settings" title=${t('nav.settings')}>${icon.settings}<span class="text">${t('nav.settings')}</span></a>
        </div>
        <button class="nav-item more ${NAV.slice(BAR).some(([h]) => active(h)) ? 'on' : ''}" aria-expanded=${!!this.menu}
          @click=${() => { this.menu = !this.menu; }}>
          ${icon.more}<span class="text">${t('nav.more')}</span>
        </button>
      </nav>
      ${this.menu ? html`<div class="scrim" @click=${() => { this.menu = false; }}></div>` : nothing}
      ${(store.me.review?.due || store.me.review?.started) && this.path !== '/review' ? html`
        <a class="banner" href="review">${t(store.me.review.started ? 'review.banner_continue' : 'review.banner')}</a>` : nothing}
      <main>${this.netBar()}${this.view()}</main>
      ${this.toastMsg ? html`<div class="toast ${this.toastMsg.isError ? 'error' : ''}" role="status">${this.toastMsg.message}
        ${this.toastMsg.action ? html`<button @click=${() => this.toastAction()}>${this.toastMsg.action.label}</button>` : nothing}</div>` : nothing}
      ${this.quick ? html`
        <div class="overlay" @click=${(e) => { if (e.target === e.currentTarget) this.closeQuick(); }}>
          <form class="dialog quick" @submit=${(e) => { e.preventDefault(); this.saveQuick(); }}>
            <h2>${t('quick.title')}</h2>
            <textarea rows="3" placeholder=${t('capture.placeholder')} .value=${this.quick.text}
              @input=${(e) => { this.quick.text = e.target.value; }} @keydown=${(e) => this.onQuickKey(e)}
              @paste=${(e) => this.quickFiles(e, e.clipboardData)} @drop=${(e) => this.quickFiles(e, e.dataTransfer)}
              @dragover=${(e) => { if (e.dataTransfer?.types?.includes('Files')) e.preventDefault(); }}></textarea>
            ${this.quick.files.length ? html`<div class="quick-files">${fileChips(this.quick.files, (i) => { this.quick.files = this.quick.files.filter((_, j) => j !== i); this.requestUpdate(); })}</div>` : nothing}
            <div class="buttons">
              <button class="primary" type="submit">${t('quick.save')}</button>
              <button type="button" class="link" @click=${() => this.closeQuick()}>${t('action.cancel')}</button>
              <small>${t('quick.hint')}</small>
            </div>
          </form>
        </div>` : nothing}
      ${this.prompt ? html`
        <div class="overlay">
          <form class="dialog" @submit=${(e) => { e.preventDefault(); this.answerPrompt('add'); }}>
            <h2>${t('prompt.next_action')}</h2>
            <p class="subject">${this.prompt.title}</p>
            <input type="text" autofocus placeholder=${t('field.action')} .value=${this.prompt.text}
              @input=${(e) => { this.prompt.text = e.target.value; }}>
            <div class="buttons">
              <button class="primary" type="submit">${t('prompt.add')}</button>
              <button type="button" @click=${() => this.answerPrompt('complete')}>${t('prompt.complete')}</button>
              <button type="button" class="link" @click=${() => this.answerPrompt('later')}>${t('prompt.later')}</button>
            </div>
          </form>
        </div>` : nothing}`;
  }
}
customElements.define('gtd-app', App);

class Login extends LitElement {
  static properties = { error: { state: true }, busy: { state: true } };
  createRenderRoot() { return this; }
  async submit(e) {
    e.preventDefault();
    const f = new FormData(e.target);
    this.busy = true;
    this.error = '';
    try {
      await store.login(f.get('user'), f.get('password'));
      this.dispatchEvent(new CustomEvent('login'));
    } catch (err) {
      this.error = t(err.message);
    }
    this.busy = false;
  }
  render() {
    return html`
      <form class="login" @submit=${(e) => this.submit(e)}>
        <h1><img src="icon.svg" alt="" width="40" height="40">gtd</h1>
        <label>${t('login.user')}<input name="user" autocomplete="username" autocapitalize="none" required autofocus></label>
        <label>${t('login.password')}<input name="password" type="password" autocomplete="current-password" required></label>
        ${this.error ? html`<p class="error">${this.error}</p>` : nothing}
        <button class="primary" ?disabled=${this.busy}>${t('login.submit')}</button>
      </form>`;
  }
}
customElements.define('gtd-login', Login);
