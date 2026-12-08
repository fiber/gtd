// gtd-note is the page of one item of any kind (/i/<id>): title, state,
// fields, the Markdown body with its editor, attachments, relations and the
// thread. Every change is sent as an op. The body is shown as the HTML the
// server rendered; the editor shows tokens as readable labels ([[Title]],
// ![[name.png]]) and maps them back to tokens on save.
import { store, net } from './store.js';
import { watch, unwatch, watching } from './watch.js';
import { t, fmtTime, fmtDate, fmtAgo } from './i18n.js';
import { View, html, nothing, stateChip, chips, dateField, timeField, select, go, back, toast, icon, rests, veiled, shown, row, who, copyButton } from './widgets.js';
import { whenOf } from './appoint.js';
import { contactCard } from './contacts.js';

const ENERGIES = ['low', 'med', 'high'].map((v) => ({ value: v, label: 'energy.' + v }));
const TIMES = ['5m', '15m', '30m', '1h', '2h+'].map((v) => ({ value: v, label: 'time.' + v }));

class Note extends View {
  static properties = {
    itemId: {}, item: { state: true }, comments: { state: true }, editing: { state: true },
    preview: { state: true }, picks: { state: true }, showOriginal: { state: true }, more: { state: true },
    showPreview: { state: true }, saveState: { state: true }, saved: { state: true }, moving: { state: true }, proposals: { state: true }, asking: { state: true }, grow: { state: true }, wording: { state: true }, taking: { state: true }, aiWait: { state: true }, areaSettings: { state: true }, noteFind: { state: true }, adding: { state: true }, joining: { state: true }, cpicks: { state: true }, apicks: { state: true }, moreMenu: { state: true },
  };

  willUpdate(changed) {
    if (changed.has('itemId') && changed.get('itemId') !== undefined) {
      this.taking = false;
      this.areaSettings = false;
      this.noteFind = null;
      this.adding = null;
      this.endHold();
      this.editing = false;
      this.cpicks = null;
      this.moreMenu = false;
      this.grow = null;
      this.wording = null;
      this.item = null;
      this.reload();
    }
  }

  // A hit of the search opens the item at the passage that matched: the
  // address says where in the text it is, the server says which block of
  // the page that is. It is brought into view and marked for a moment, once.
  async showPlace() {
    const at = new URLSearchParams(location.search).get('at');
    if (at === null) return;
    history.replaceState(history.state, '', location.pathname);
    let res;
    try { res = await store.blockAt(this.itemId, at); } catch { return; } // the page is there without it
    await this.updateComplete;
    const el = this.querySelector('.item-body [id=b' + Number(res.block) + ']');
    if (!el) return;
    el.scrollIntoView({ block: 'center' });
    el.classList.add('found');
    setTimeout(() => el.classList.remove('found'), 3000);
  }

  async reload() {
    const id = this.itemId;
    const item = await this.run(() => store.item(id));
    if (!item || id !== this.itemId) return;
    this.item = item;
    this.showPlace();
    this.comments = (await this.run(() => store.comments(id))) || [];
    if (!this.editing && new URLSearchParams(location.search).get('edit')) {
      history.replaceState(history.state, '', location.pathname);
      this.startEdit();
    }
  }

  // Every change on this page is stored at once; "Saved" says so each time.
  async set(field, value) {
    const res = await this.run(() => store.patch(this.item, { [field]: value }));
    if (res) this.saved = (this.saved || 0) + 1;
    return res;
  }

  // The way up: the project an action or note is in, or the project a
  // project is part of, as a chip that opens its plan.
  upLink() {
    const it = this.item;
    const id = it.kind === 'project' ? it.parent : it.project;
    const up = id && (it.options?.projects || []).find((x) => x.id === id);
    const title = up?.title || (it.kind === 'project' ? '' : it.project_title);
    // Where the item belongs, on a line of its own above the title: its
    // area, then its project (for a project: the one it is part of).
    const area = it.kind !== 'area' && it.area && it.area_title;
    if (!title && !area) return nothing;
    return html`<div class="where">
      ${area ? html`<a href=${'i/' + it.area}>${it.area_title}</a>` : nothing}
      ${area && title ? html`<span class="sep">›</span>` : nothing}
      ${title ? html`<a href=${'p/' + id} title=${t('item.open_project', { title })}>${title}</a>` : nothing}
    </div>`;
  }

  // Where Back goes when the page was opened directly.
  home() {
    const it = this.item;
    if (it.project) return '/p/' + it.project;
    return { capture: '/inbox', note: '/notes', project: '/projects' }[it.kind] || '/engage';
  }

  // AI, on request: ask for task lines in this text. What comes back is a
  // list to tick; nothing changes until "Add to the note". The button is
  // there with any backend; if the item's space does not allow it, the
  // server says so when it is pressed.
  aiAllowed() {
    return !!store.me.ai?.on;
  }
  async suggest() {
    this.asking = true;
    this.proposals = null;
    try {
      const res = await store.suggestTaskLines(this.item.id);
      this.proposals = res.lines.map((l) => ({ ...l, on: true }));
      if (!res.lines.length) toast(t('tasklines.none'));
    } catch (e) {
      toast(t(e.message), true);
    }
    this.asking = false;
  }
  async addProposals() {
    const lines = this.proposals.filter((l) => l.on).map(({ who, text }) => ({ who, text }));
    if (!lines.length) return;
    const res = await this.run(() => store.addTaskLines(this.item.id, lines));
    if (!res) return;
    this.proposals = null;
    toast(t('tasklines.added', { n: res.added }));
    await this.reload();
  }

  // Move to another space: first ask what would move and who would see it,
  // then, confirmed, do it. The item keeps its address.
  async moveTo(space, confirm) {
    if (!space) return;
    const res = await this.run(() => store.moveItem(this.item.id, space, confirm));
    if (!res) return;
    if (!confirm) {
      this.moving = { ...res, id: space };
      return;
    }
    this.moving = null;
    toast(t('move.done', { n: res.moved }));
    await this.reload();
  }

  // Hand a delegated action back, with the reason in its thread.
  async handBack(e) {
    e.preventDefault();
    const it = this.item;
    const why = e.target.why.value.trim();
    if (!why) return;
    await this.run(() => store.ops(it.space, [
      { type: 'comment', item: it.id, payload: { body: why } },
      { type: 'patch', item: it.id, base_rev: it.rev, changes: [{ field: 'owner', old: it.owner, new: it.delegated_by }] },
    ]));
    toast(t('item.handed_back'));
  }

  // ---- body editor ----
  //
  // A textarea with a live preview beside it on wide screens (a toggle on
  // narrow ones). It saves by itself shortly after typing stops, and when the
  // page is left. Images can be pasted or dropped in.

  get area() { return this.querySelector('.editor'); }
  get wide() { return window.matchMedia('(min-width: 1000px)').matches; }

  // What others can change too is held while it is edited: the server says
  // whether it is ours, and who has it if not. The hold is renewed while the
  // editor is open.
  async startEdit() {
    if (this.item.shared) {
      const id = this.item.id;
      const h = await this.run(() => store.hold(id));
      if (!h) return;
      if (!h.mine) {
        toast(t('note.held', { name: h.held_by.name }), true);
        return this.reload();
      }
      this.endHold();
      this._held = id;
      // Closing the tab or the browser gives it back at once. A page that
      // comes back from the browser's cache takes it again with the next
      // renewal.
      this._leaving = () => store.releaseLeaving(id);
      window.addEventListener('pagehide', this._leaving);
      this._holdTimer = setInterval(async () => {
        try {
          const again = await store.hold(id);
          if (!again.mine) toast(t('note.held', { name: again.held_by.name }), true);
        } catch { /* no connection right now: the next round asks again */ }
      }, h.renew * 1000);
      await this.reload(); // what the last editor left
      if (!this.item || this.item.id !== id) return this.endHold();
    }
    this.refs = new Map(this.item.refs.map((r) => [r.label, r.token]));
    this.editText = this.item.body_edit;
    this.editing = true;
    this.showPreview = false;
    this.preview = this.item.body_html;
    this.saveState = 'saved';
  }

  // The thread is looked at again every few seconds while the page is in
  // front, so that an answer shows without a reload; with it the page, since
  // an answer can change what the item says (back with you, done there).
  connectedCallback() {
    super.connectedCallback();
    this._live = setInterval(() => this.liveThread(), 10000);
    this._onWatch = () => this.requestUpdate();
    window.addEventListener('gtd-watch', this._onWatch);
  }

  async liveThread() {
    const id = this.itemId;
    if (!this.item || this.item.id !== id || document.hidden || net.offline) return;
    let list;
    try { list = await store.comments(id); } catch { return; }
    const sig = (l) => (l || []).map((c) => c.id + (c.deleted ? 'x' : '')).join();
    if (id !== this.itemId || sig(list) === sig(this.comments)) return;
    if (this.editing) this.comments = list;
    else this.reload();
  }

  async setWatch(on) {
    if (!on) return unwatch(this.item.id);
    if (!(await watch(this.item, this.comments))) toast(t('watch.in_page'));
  }

  endHold() {
    if (!this._held) return;
    clearInterval(this._holdTimer);
    window.removeEventListener('pagehide', this._leaving);
    store.release(this._held).catch(() => { /* it ends by itself */ });
    this._held = null;
  }

  disconnectedCallback() {
    if (this.editing) this.saveNow().finally(() => this.endHold()); // leaving the page: do not lose the text
    else this.endHold();
    clearInterval(this._live);
    window.removeEventListener('gtd-watch', this._onWatch);
    super.disconnectedCallback();
  }

  // toTokens replaces the labels the editor shows by the stored tokens.
  toTokens(text) {
    const labels = [...this.refs.keys()].sort((a, b) => b.length - a.length);
    for (const l of labels) text = text.replaceAll(l, this.refs.get(l));
    return text;
  }

  // addRef registers a label for a token and returns the label to insert.
  addRef(lbl, token) {
    let l = lbl;
    for (let n = 2; this.refs.has(l) && this.refs.get(l) !== token; n += 1) {
      l = lbl.endsWith(']]') ? `${lbl.slice(0, -2)} (${n})]]` : `${lbl} (${n})`;
    }
    this.refs.set(l, token);
    return l;
  }

  insert(text, replaceFrom) {
    const a = this.area;
    const start = replaceFrom ?? a.selectionStart;
    a.setRangeText(text, start, a.selectionEnd, 'end');
    a.focus();
    this.changed();
  }

  // changed runs on every edit: preview soon, save a little later.
  changed() {
    this.saveState = 'unsaved';
    clearTimeout(this._previewTimer);
    clearTimeout(this._saveTimer);
    this._previewTimer = setTimeout(() => this.refreshPreview(), 400);
    this._saveTimer = setTimeout(() => this.saveNow(), 1500);
  }

  async refreshPreview() {
    if (!this.editing || !this.area) return;
    try {
      const res = await store.render(this.item.id, this.toTokens(this.area.value));
      this.preview = res.html;
    } catch { /* the preview is a convenience */ }
  }

  // saveNow stores the text if it changed. One save runs at a time; a change
  // made meanwhile is saved right after.
  async saveNow() {
    clearTimeout(this._saveTimer);
    const area = this.area;
    if (!area || !this.item) return true;
    if (this._saving) {
      this._again = true;
      return true;
    }
    const body = this.toTokens(area.value);
    if (body === (this.item.body || '')) {
      this.saveState = 'saved';
      return true;
    }
    this._saving = true;
    this.saveState = 'saving';
    let ok = true;
    try {
      const item = this.item;
      await store.patch(item, { body });
      // Keep typing without waiting for the reload: this is the new state.
      if (this.item === item) this.item = { ...item, body, rev: item.rev + 1 };
      this.saveState = 'saved';
    } catch (e) {
      ok = false;
      this.saveState = 'unsaved';
      toast(t(e.message), true);
    }
    this._saving = false;
    if (this._again) {
      this._again = false;
      return this.saveNow();
    }
    return ok;
  }

  async done() {
    if (await this.saveNow()) {
      this.editing = false;
      this.endHold();
      this.reload();
    }
  }

  // detach takes an attachment off the item. Undo puts it back, and the
  // text as it was.
  // transcribe asks the server's speech model for the words of a recording;
  // the server adds them to the text.
  async transcribe(a) {
    this.transcribing = a.sha256;
    this.requestUpdate();
    const out = await this.run(() => store.transcribe(this.item.id, a.sha256));
    this.transcribing = '';
    if (out) { toast(t(out.text ? 'item.transcribed' : 'item.transcribe_empty')); if (out.text) await this.reload(); }
    this.requestUpdate();
  }

  async detach(att) {
    const it = this.item;
    const before = it.body || '';
    if (!(await this.run(() => store.detach(it, att)))) return;
    const undo = async () => {
      await store.ops(it.space, [{ type: 'attach', item: it.id, payload: { sha256: att.sha256, name: att.name, mime: att.mime, size: att.size } }]);
      const now = await store.item(it.id);
      if ((now.body || '') !== before) await store.patch(now, { body: before });
    };
    toast(t('item.detached', { name: att.name }), false, { label: t('action.undo'), run: undo });
  }

  async attachFiles(files) {
    for (const f of files) {
      const att = await this.run(() => store.attach(this.item, f));
      if (!att) return;
      if (this.editing) {
        const image = (att.mime || '').startsWith('image/');
        const lbl = this.addRef(`${image ? '!' : ''}[[${att.name}]]`, `${image ? '!' : ''}[[att:${att.sha256}]]`);
        this.insert(lbl + '\n');
      }
    }
  }

  attach(e) {
    const files = [...e.target.files];
    e.target.value = '';
    return this.attachFiles(files);
  }

  // Typing "[[" opens the link picker: a title search (SPEC §3.3).
  async onInput() {
    this.changed();
    const a = this.area;
    const before = a.value.slice(0, a.selectionStart);
    const m = before.match(/\[\[([^[\]\n]{0,60})$/);
    if (!m) {
      this.picks = null;
      return;
    }
    const from = before.length - m[0].length;
    const found = await this.run(() => store.pick(m[1]));
    if (found && this.area.selectionStart === a.selectionStart) {
      this.picks = { from, list: found.filter((x) => x.id !== this.item.id) };
    }
  }

  pick(x) {
    this.insert(this.addRef(`[[${x.title}]]`, `[[${x.id}]]`), this.picks.from);
    this.picks = null;
  }

  // The Link button does what typing "[[" does.
  linkHere() {
    this.insert('[[');
    this.onInput();
  }

  // The same in the thread: "[[" or the button opens the picker, the line
  // shows the title, and what is sent names the item.
  async onCommentInput(a) {
    this.apicks = this.atPicks(a);
    const before = a.value.slice(0, a.selectionStart);
    const m = before.match(/\[\[([^[\]\n]{0,60})$/);
    if (!m) {
      this.cpicks = null;
      return;
    }
    const at = a.selectionStart;
    const found = await this.run(() => store.pick(m[1]));
    if (found && a.selectionStart === at) this.cpicks = { from: before.length - m[0].length, list: found.filter((x) => x.id !== this.item.id) };
  }

  commentPick(a, x) {
    this.crefs ||= new Map();
    let lbl = `[[${x.title}]]`;
    for (let n = 2; this.crefs.has(lbl) && this.crefs.get(lbl) !== `[[${x.id}]]`; n += 1) lbl = `[[${x.title} (${n})]]`;
    this.crefs.set(lbl, `[[${x.id}]]`);
    a.setRangeText(lbl + ' ', this.cpicks.from, a.selectionStart, 'end');
    a.focus();
    this.cpicks = null;
  }

  // "@" in the thread field offers whom the entry can address: a person
  // (they are told), an assistant of the user's (it is asked and answers in
  // the thread) and, at the beginning of an entry, the model ("@ai") and
  // the notes ("@notes"). A name written out without picking does the same.
  atPicks(a) {
    const before = a.value.slice(0, a.selectionStart);
    const m = before.match(/(^|[\s(])@([^\s@[]{0,30})$/);
    if (!m) return null;
    const q = m[2].toLowerCase();
    const from = before.length - m[2].length - 1;
    const list = [];
    if (store.me.ai?.on && !before.slice(0, from).trim()) {
      list.push({ name: 'ai', hint: t('thread.at_ai', { model: store.me.ai.name }) }, { name: 'notes', hint: t('thread.at_notes') });
    }
    for (const name of store.me.agents || []) list.push({ name, hint: t('thread.at_agent') });
    for (const [id, name] of Object.entries(store.me.names || {})) if (id !== store.me.user.id) list.push({ name, hint: t('thread.at_person') });
    const found = list.filter((x) => x.name.toLowerCase().split(/\s+/).some((w, i, all) => all.slice(i).join(' ').startsWith(q)));
    return found.length ? { from, list: found.slice(0, 8) } : null;
  }

  atPick(a, x) {
    a.setRangeText('@' + x.name + ' ', this.apicks.from, a.selectionStart, 'end');
    a.focus();
    this.apicks = null;
  }

  commentText(input) {
    let text = input.value.trim();
    for (const l of [...(this.crefs || new Map()).keys()].sort((x, y) => y.length - x.length)) text = text.replaceAll(l, this.crefs.get(l));
    return this.withMentions(text);
  }

  // "[[A title]]" written or pasted without picking becomes the link it
  // looks like, where exactly one item has that title. Anything else stays
  // as written.
  async linked(text) {
    const names = [...new Set([...text.matchAll(/\[\[([^[\]|\n]{2,200})\]\]/g)].map((m) => m[1]))]
      .filter((n) => !/^[0-9A-Za-z_-]{1,40}$/.test(n) && !n.startsWith('att:'));
    for (const name of names) {
      let found;
      try { found = await store.pick(name.slice(0, 60)); } catch { continue; }
      const same = (found || []).filter((x) => x.title === name && x.id !== this.item.id);
      if (same.length === 1) text = text.replaceAll(`[[${name}]]`, `[[${same[0].id}]]`);
    }
    return text;
  }

  // "@Name" written out for someone with an account here becomes that
  // person's token, as if picked: their full name, their first name where
  // only one has it, or their id. The server says who is told. The same for
  // an assistant of the user's by its name: the entry is then a question
  // to it.
  withMentions(text) {
    const people = Object.entries(store.me?.names || {}).filter(([id]) => id !== store.me.user.id).map(([id, name]) => [name, `@[user:${id}]`, id]);
    const all = [...people, ...(store.me?.agents || []).map((name) => [name, `@[agent:${name}]`])];
    const firsts = {};
    for (const [name] of all) { const f = name.split(/\s+/)[0].toLowerCase(); firsts[f] = (firsts[f] || 0) + 1; }
    const forms = [];
    for (const [name, token, id] of all) {
      forms.push([name, token]);
      if (id) forms.push([id, token]);
      const f = name.split(/\s+/)[0];
      if (firsts[f.toLowerCase()] === 1) forms.push([f, token]);
    }
    forms.sort((x, y) => y[0].length - x[0].length);
    // Looking behind, not taking the space before the "@": the name before
    // it may have taken it, and a second name in one entry would be missed.
    return text.replace(/(?<=^|[\s(])@([^\s@\[][^@\n]*)/g, (all, rest) => {
      const low = rest.toLowerCase();
      for (const [form, token] of forms) {
        const f = form.toLowerCase();
        if (low.startsWith(f) && !/[\p{L}\p{N}_-]/u.test(rest.charAt(f.length))) return `${token}${rest.slice(f.length)}`;
      }
      return all;
    });
  }

  // After a thread entry: whoever was named and cannot see the item was
  // not told. Say so, and offer to share it with them.
  afterComment(res) {
    for (const m of res?.unseen_mentions || []) {
      const name = who('@' + m.user);
      const can = this.item && !this.item.read_only && this.canShare(this.item);
      toast(t('mention.unseen', { name }), false, can ? { label: t('mention.share', { name }), run: () => this.shareWith(m.user, false) } : undefined);
    }
  }

  // Pasting an image attaches it. Pasting an item's URL inserts a link to it.
  async onPaste(e) {
    const files = [...(e.clipboardData?.files || [])];
    if (files.length) {
      e.preventDefault();
      // A screenshot from the clipboard has no useful name.
      const stamp = new Date().toISOString().slice(0, 19).replace(/[T:]/g, '-');
      await this.attachFiles(files.map((f) => (/^image\.\w+$/.test(f.name) ? new File([f], `pasted-${stamp}.${f.name.split('.').pop()}`, { type: f.type }) : f)));
      return;
    }
    const text = (e.clipboardData?.getData('text') || '').trim();
    const m = text.match(/^https?:\/\/[^/\s]+\/i\/([0-9A-Za-z_-]+)$/);
    if (!m || !text.startsWith(location.origin + '/')) return;
    e.preventDefault();
    const x = await this.run(() => store.item(m[1]));
    this.insert(x ? this.addRef(`[[${x.title}]]`, `[[${x.id}]]`) : text);
  }

  onDrop(e) {
    const files = [...(e.dataTransfer?.files || [])];
    if (!files.length) return;
    e.preventDefault();
    this.attachFiles(files);
  }

  onEditorKey(e) {
    if (e.key === 'Escape' && this.picks) {
      this.picks = null;
      e.stopPropagation();
    } else if (e.key === 's' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      this.saveNow();
    }
  }

  // Choosing a template on an empty item fills in the template's skeleton.
  setTemplate(key) {
    const tpl = this.item.templates.find((x) => x.key === key);
    const changes = { template: key };
    if (tpl?.body && !(this.item.body || '').trim()) changes.body = tpl.body;
    return this.run(() => store.patch(this.item, changes));
  }

  // ---- actions ----

  // From the trash the way back is "Restore", from done or dropped "Reopen":
  // the plain state name would not say that.
  moveLabel(state) {
    const from = this.item.state;
    if (from === 'trashed') return t('transition.restore');
    if (from === 'done' || from === 'dropped') return t('transition.reopen');
    return t('transition.' + state);
  }

  // Trashing leaves the page: there is nothing more to do with the item. The
  // toast offers the way back.
  async move(state) {
    const it = this.item;
    const res = await this.run(() => store.transition(it, state));
    if (!res || state !== 'trashed') return;
    const undo = async () => {
      const now = await store.item(it.id);
      await store.transition(now, now.transitions[0]);
    };
    toast(t('item.trashed_toast'), false, { label: t('action.undo'), run: undo });
    if (history.length > 1) history.back();
    else go('/projects');
  }

  // A note from this item, with a link back. From a note it starts empty: an
  // idea that grows out of another. From anything else it starts with the
  // text written there, files included: what was collected while doing an
  // action becomes reference material. The source keeps its text.
  // A note is attached to an action or project by a link in its text: it
  // then shows in the text and under "Links to", and when the action is
  // given to someone, the note's text goes along.
  findNote(q) {
    clearTimeout(this._noteWait);
    this._noteWait = setTimeout(async () => {
      const found = q.trim().length < 2 ? [] : (await this.run(() => store.pick(q.trim())) || []);
      const have = (this.item.links_to || []).map((x) => x.id);
      if (this.noteFind) this.noteFind = { q: q.trim(), found: found.filter((x) => x.kind === 'note' && !have.includes(x.id)).slice(0, 12) };
    }, 200);
  }

  async attachNote(n) {
    const body = (this.item.body || '').trimEnd();
    if (await this.set('body', (body ? body + '\n\n' : '') + `[[${n.id}]]\n`)) { this.noteFind = null; await this.reload(); }
  }

  // An action that comes out of a note: linked to it, in the same place.
  async actionFrom() {
    const it = this.item;
    // Out of a shared document it is the user's own action, linked to it.
    const res = await this.run(() => store.create(it.docs ? store.me.user.id : it.space, {
      kind: 'action', state: 'next', title: it.title, ...(it.docs ? {} : { derived_from: [it.id] }),
      project: it.project || '', area: it.project ? '' : it.area || '', body: `[[${it.id}]]\n`,
    }));
    if (res) go('/i/' + res.ops[0].item);
  }

  async fork() {
    const it = this.item;
    const carry = it.kind !== 'note' && !!(it.body || '').trim();
    const res = await this.run(() => store.create(it.space, {
      kind: 'note', state: it.project ? 'filed' : 'unsorted', project: it.project || '',
      title: carry ? it.title : t('note.fork_title', { title: it.title }), derived_from: [it.id],
      body: `[[${it.id}]]\n\n` + (carry ? it.body.trim() + '\n' : ''),
      ...(carry && it.attachments?.length ? { attachments: it.attachments } : {}),
    }));
    if (res) go('/i/' + res.ops[0].item + '?edit=1');
  }

  // How the title is put: hints from its shape (the server's, unless turned
  // off in Settings), and on request what the model says about its wording,
  // with a proposal to take or leave.
  async checkWording() {
    this.wording = { asking: true };
    const res = await this.run(() => store.wording(this.item.id));
    this.wording = res || null;
  }

  async useWording() {
    const title = this.wording.title;
    this.wording = null;
    await this.set('title', title);
  }

  coach(it) {
    if (!['action', 'project'].includes(it.kind) || ['done', 'dropped', 'trashed'].includes(it.state)) return nothing;
    const text = {
      one_word: () => (it.kind === 'project' ? t('coach.one_word_project') : t('coach.one_word_action')),
      same_as_project: () => t('coach.same_as_project'),
      like_action: () => t('coach.like_action'),
      two_steps: () => t('coach.two_steps'),
      question: () => t('coach.question'),
    };
    const hints = (it.hints || []).filter((h) => text[h]);
    const ai = store.me.ai?.on && store.me.user.coach;
    const w = this.wording;
    if (!hints.length && !ai) return nothing;
    return html`
      <div class="coach">
        ${hints.length ? html`<ul>${hints.map((h) => html`<li>${text[h]()}</li>`)}</ul>` : nothing}
        ${ai ? html`<button class="quiet" ?disabled=${!!w?.asking} title=${t('coach.check_hint', { model: store.me.ai.name })}
          @click=${() => this.checkWording()}>${w?.asking ? t('tasklines.asking') : '✦ ' + t('coach.check')}</button>` : nothing}
        ${w && !w.asking ? html`<p class="verdict">
          <span><b>${w.fits ? t('coach.fits') : t('coach.fits_not')}</b> ${w.why}</span>
          ${w.title ? html`<span class="proposal">✦ ${w.title}</span>
            <button class="primary" @click=${() => this.useWording()}>${t('coach.use')}</button>` : nothing}
          <button @click=${() => { this.wording = null; }}>${t('action.close')}</button></p>` : nothing}
      </div>`;
  }

  // The last step of carrying an area to another server: with the receipt
  // shown there, it is removed here.
  async carriedAway(e) {
    e.preventDefault();
    const f = e.target;
    const res = await this.run(() => store.carriedAway(this.item.id, f.receipt.value.trim(), f.to.value.trim()));
    if (!res) return;
    toast(t('carry.removed', { n: res.removed }));
    go('/areas');
  }

  // Two areas that are one: this one goes into the other, with everything in it.
  // Adding what exists to a project: the server says what fits (open actions
  // without a project, projects that could go under it), by the words typed
  // or, with none, by closeness to the project.
  async findFits(q, wait = 200) {
    clearTimeout(this._fitWait);
    this._fitWait = setTimeout(async () => {
      const id = this.item.id;
      const res = await this.run(() => store.fits(id, q.trim()));
      if (res && this.adding && this.item?.id === id) this.adding = { q: q.trim(), items: res.items || [], meaning: res.by_meaning };
    }, wait);
  }

  async takeIn(b) {
    if (!await this.run(() => store.take(this.item.id, b.id))) return;
    const q = this.adding?.q || '';
    await this.reload();
    this.adding = { q, items: [] };
    this.findFits(q, 0);
  }

  async setOnInbox(on) {
    await this.run(() => store.onInbox(this.item.id, on));
    this.reload();
  }

  async setDefault(on) {
    await this.run(() => store.defaultArea(this.item.id, on));
    this.reload();
  }

  async mergeInto(e) {
    e.preventDefault();
    const into = e.target.into.value;
    if (!into) return;
    const res = await this.run(() => store.mergeArea(this.item.id, into));
    if (!res) return;
    toast(t('area.merged', { n: res.moved }));
    go('/i/' + into);
  }

  // What grows out of an action: a step before or after it, a project around
  // it, giving it to someone. The server decides what each means.
  async addStep(e) {
    e.preventDefault();
    const f = e.target, where = this.grow, title = f.title.value.trim();
    if (!title) return;
    const res = await this.run(() => store.stepBeside(this.item.id, where, title, where === 'after' || f.link.checked));
    if (!res) return;
    this.grow = null;
    toast(t('grow.added', { title }), false, { label: t('grow.open'), run: () => go('/i/' + res.id) });
    await this.reload();
  }

  async makeProject() {
    const res = await this.run(() => store.projectAround(this.item.id));
    if (!res) return;
    toast(t('grow.project_made', { n: res.moved }));
    go('/p/' + res.id); // the plan: what it says is there, and the steps are added there
  }

  async delegate(e) {
    e.preventDefault();
    const to = e.target.to.value.trim();
    if (!to) return;
    const res = await this.run(() => store.delegate(this.item.id, to));
    if (!res) return;
    this.grow = null;
    toast(res.owner ? t('grow.delegated_owner', { name: res.owner })
      : res.given_to ? t('grow.delegated_user', { name: res.given_to }) : t('grow.delegated_name', { name: res.waiting_on }));
    await this.reload();
  }

  // What is pressed rarely is behind the ⋯ at the top right, so that the
  // rows of buttons stay short: setting an open item aside (Someday) or
  // throwing an action or project away, a note out of an action, making a
  // project of it, and handing it to a linked server.
  tucked(it, state) {
    return !['trashed', 'done', 'dropped'].includes(it.state) && (state === 'someday' || (state === 'trashed' && ['action', 'project'].includes(it.kind)));
  }

  // A project that does not exist yet, named where the item is looked at:
  // it is made, and the item goes into it.
  async newProject(e) {
    e.preventDefault();
    const title = e.target.title.value.trim();
    if (!title) return;
    const res = await this.run(() => store.newProjectFor(this.item.id, title));
    if (!res) return;
    this.naming = false;
    toast(t('item.new_project_made'), false, { label: t('followup.open'), run: () => go('/p/' + res.id) });
    this.reload();
  }

  // What the agent asks here becomes an action of the user's own.
  async followUp() {
    const res = await this.run(() => store.followUp(this.item.id));
    if (!res) return;
    toast(t('followup.made'), false, { label: t('followup.open'), run: () => go('/i/' + res.id) });
    this.reload();
  }

  // The page of an item someone shared with this user: what it says, its
  // files, its decisions and its thread, to read and to write in. Nothing
  // on it changes the item.
  sharedPage(it) {
    return html`
      <article class="item kind-${it.kind} shared-item">
        <div class="backline"><button class="back" @click=${() => back('/shared')}>‹ ${t('action.back')}</button></div>
        <header>
          <span class="meta"><span class="chip">${t('kind.' + it.kind)}</span>${stateChip(it.state)}<span class="chip">${t('share.by', { name: who('@' + it.shared_by) })}</span></span>
          <h1>${it.title}</h1>
        </header>
        <p class="notice">${t('share.yours_to_read', { name: who('@' + it.shared_by) })}</p>
        <div class="body item-body" .innerHTML=${it.body_html}></div>
        ${(it.attachments || []).filter((a) => (a.mime || '').startsWith('image/')).map((a) => html`
          <a class="att-shown" href=${'api/v1/att/' + a.sha256} target="_blank" rel="noopener" title=${a.name}><img class="att" src=${'api/v1/att/' + a.sha256} alt=${a.name} loading="lazy"></a>`)}
        ${(it.attachments || []).filter((a) => (a.mime || '').startsWith('audio/')).map((a) => html`
          <audio class="att-audio" controls preload="none" src=${'api/v1/att/' + a.sha256} title=${a.name}></audio>`)}
        <div class="buttons">${it.markdown ? copyButton(it.markdown) : nothing}</div>
        ${(it.attachments || []).length ? html`<div class="related"><label>${t('item.attachments')}</label>
          ${it.attachments.map((a) => html`<span class="chip file"><a href=${'api/v1/att/' + a.sha256} target="_blank" rel="noopener">${a.name}</a></span>`)}</div>` : nothing}
        ${this.decisions()}
        <section class="thread">
          <h2>${t('thread.title')}</h2>
          ${(this.comments || []).filter((c) => !c.in_decision).map((c) => this.comment(c))}
          <form class="inline" @submit=${async (e) => {
            e.preventDefault();
            const input = e.target.querySelector('textarea');
            if (!input.value.trim() || this.sending) return;
            this.sending = true;
            try {
              if (await this.run(async () => { await store.comment(this.item, this.withMentions(input.value.trim())); return true; })) { input.value = ''; this.reload(); }
            } finally { this.sending = false; }
          }}>
            <textarea rows="1" placeholder=${t('thread.add')} @keydown=${(e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); e.target.form.requestSubmit(); } }}></textarea>
            <button>${t('action.add')}</button>
          </form>
        </section>
      </article>`;
  }

  // Sharing this one item with someone who is not in its space: they read
  // it and write in its thread.
  canShare(it) {
    return ['action', 'project', 'note'].includes(it.kind) && it.state !== 'trashed' && !it.confidential;
  }

  sharePeople(it) {
    const mine = (store.me.spaces || []).find((sp) => sp.id === it.space);
    return Object.entries(store.me.names || {}).map(([id, name]) => ({ id, name }))
      .filter((p) => p.id !== store.me.user.id && (store.me.users || []).includes(p.name) && !(it.viewers || []).includes(p.id) && !(mine?.members || []).includes(p.id))
      .sort((a, b) => a.name.localeCompare(b.name));
  }

  async shareWith(user, off) {
    if (await this.run(async () => { await store.share(this.item.id, user, off); return true; })) {
      toast(t(off ? 'share.stopped' : 'share.done', { name: who('@' + user) }));
      this.sharing = false;
      this.reload();
    }
  }

  sharingNotice(it) {
    const viewers = it.viewers || [];
    if (!viewers.length && !this.sharing) return nothing;
    const people = this.sharing ? this.sharePeople(it) : [];
    return html`<div class="notice sharing">
      ${viewers.length ? html`<p><span>${t('share.with')}</span>
        ${viewers.map((u) => html`<span class="chip">${who('@' + u)} <button class="x" title=${t('share.stop', { name: who('@' + u) })} aria-label=${t('share.stop', { name: who('@' + u) })} @click=${() => this.shareWith(u, true)}>×</button></span>`)}
        <small>${t('share.what')}</small></p>` : nothing}
      ${this.sharing ? html`<p><span>${t('share.pick')}</span>
        ${people.length ? chips(people.map((p) => ({ value: p.id, text: p.name })), [], (u) => this.shareWith(u, false)) : html`<span class="empty">${t('share.nobody')}</span>`}
        <button class="link" @click=${() => { this.sharing = false; this.requestUpdate(); }}>${t('action.cancel')}</button>
        ${viewers.length ? nothing : html`<small>${t('share.what')}</small>`}</p>` : nothing}
    </div>`;
  }

  rarely(it) {
    const out = it.transitions.filter((s) => this.tucked(it, s)).map((s) => ({ label: this.moveLabel(s), run: () => this.move(s) }));
    if (it.kind !== 'capture' && it.kind !== 'note' && it.state !== 'trashed') out.push({ label: t('note.fork'), run: () => this.fork() });
    if (it.kind === 'action' && !['done', 'dropped', 'trashed'].includes(it.state)) out.push({ label: t('grow.project'), title: t('grow.project_hint'), run: () => this.makeProject() });
    for (const name of it.hand_to || []) out.push({ label: t('item.hand_over', { name }), run: () => this.handOver(name) });
    if (this.canShare(it) && (store.me.users || []).length) out.push({ label: t('share.open'), title: t('share.what'), run: () => { this.sharing = true; this.requestUpdate(); } });
    return out;
  }

  moreButton(it) {
    const list = this.rarely(it);
    if (!list.length) return nothing;
    const close = () => { this.moreMenu = false; };
    return html`<div class="more-menu" @keydown=${(e) => { if (e.key === 'Escape' && this.moreMenu) { e.stopPropagation(); close(); this.querySelector('.more-menu .dots')?.focus(); } }}>
      <button class="dots" aria-label=${t('item.more')} title=${t('item.more')} aria-haspopup="menu" aria-expanded=${this.moreMenu ? 'true' : 'false'}
        @click=${() => { this.moreMenu = !this.moreMenu; }}>⋯</button>
      ${this.moreMenu ? html`<div class="menu-scrim" @click=${close}></div>
        <div class="menu-list" role="menu">${list.map((x) => html`
          <button role="menuitem" title=${x.title || ''} @click=${() => { close(); x.run(); }}>${x.label}</button>`)}</div>` : nothing}
    </div>`;
  }

  // The buttons for it, under the text, and the one-line form of the one chosen.
  growing(it) {
    if (it.kind !== 'action' || it.state === 'trashed') return nothing;
    const open = !['done', 'dropped'].includes(it.state);
    const pick = (what) => () => {
      this.grow = this.grow === what ? null : what;
      this.updateComplete.then(() => this.querySelector('form.grow input[type=text]')?.focus());
    };
    const shared = store.space(it.space)?.kind === 'shared';
    const names = [...new Set([...(it.give_agents || []), ...(shared ? store.space(it.space).members : []), ...(store.me.users || []), ...(it.options.people || [])])].filter((n) => n !== store.me.user.id);
    return html`
      <div class="buttons grow">
        ${open ? html`<button class=${this.grow === 'before' ? 'on' : ''} title=${t('grow.before_hint')} @click=${pick('before')}>${t('grow.before')}</button>` : nothing}
        <button class=${this.grow === 'after' ? 'on' : ''} title=${t('grow.after_hint')} @click=${pick('after')}>${t('grow.after')}</button>
        ${open ? html`${this.item.handed_to ? nothing : html`<button class=${this.grow === 'delegate' ? 'on' : ''} @click=${pick('delegate')}>${t('grow.delegate')}</button>`}` : nothing}
      </div>
      ${this.grow === 'before' || this.grow === 'after' ? html`
        <form class="notice handback grow" @submit=${(e) => this.addStep(e)}>
          <input type="text" name="title" required maxlength="200" placeholder=${this.grow === 'before' ? t('grow.before_title') : t('grow.after_title')} aria-label=${this.grow === 'before' ? t('grow.before_title') : t('grow.after_title')}>
          ${this.grow === 'before' ? html`<label class="check"><input type="checkbox" name="link" checked> <span>${t('grow.link')}</span></label>` : nothing}
          <button type="submit" class="primary">${t('action.add')}</button>
          <button type="button" @click=${() => { this.grow = null; }}>${t('action.cancel')}</button>
          <small>${this.grow === 'before' ? t('grow.before_hint') : t('grow.after_hint')}</small>
        </form>` : nothing}
      ${this.grow === 'delegate' ? html`
        <form class="notice handback grow" @submit=${(e) => this.delegate(e)}>
          <input type="text" name="to" required maxlength="100" list="delegates" placeholder=${t('grow.delegate_to')} aria-label=${t('grow.delegate_to')}>
          <datalist id="delegates">${names.map((n) => html`<option value=${n}></option>`)}</datalist>
          <button type="submit" class="primary">${t('grow.delegate_do')}</button>
          <button type="button" @click=${() => { this.grow = null; }}>${t('action.cancel')}</button>
          <small>${shared ? t('grow.delegate_hint') : (store.me.users || []).length ? t('grow.delegate_hint_users') : t('grow.delegate_hint_personal')}</small>
        </form>` : nothing}`;
  }

  // Hand an action to the person on a linked server. It stays here, waiting.
  // An assistant takes what waits for its name.
  // What the typed words mean, not only what they spell: the search, a
  // moment after the typing stops.
  findAlike() {
    clearTimeout(this.alikeTimer);
    const q = (this.blockFind || '').trim().toLowerCase();
    if (q.length < 3) { this.blockAlike = null; return; }
    this.alikeTimer = setTimeout(async () => {
      let res;
      try { res = await store.search(q); } catch { res = null; }
      if ((this.blockFind || '').trim().toLowerCase() !== q) return;
      const open = (h) => !['done', 'dropped', 'trashed'].includes(h.state);
      this.blockAlike = { q, hits: (res?.hits || []).filter((h) => h.space === this.item.space && (h.kind === 'action' || h.kind === 'project') && open(h)) };
      this.requestUpdate();
    }, 350);
  }

  // A whole project as one piece of work for an agent.
  async projectToAgent(name) {
    const res = await this.run(() => store.projectToAgent(this.item.id, name));
    if (!res) return;
    toast(t('item.project_given', { name: res.agent }), false, { label: t('followup.open'), run: () => go('/i/' + res.id) });
    this.reload();
  }

  async giveAgent(name) {
    if (!await this.set('waiting_on', name)) return;
    toast(t('item.given_agent', { name }));
    await this.reload();
  }

  async handOver(link) {
    if (!await this.run(() => store.handOver(this.item.id, link))) return;
    toast(t('item.handed_over', { name: link }));
    await this.reload();
  }

  // "This is already one of mine": the server says which of the user's open
  // actions and projects could stand in for what was handed to them.
  async findJoin(q, wait = 200) {
    clearTimeout(this._joinWait);
    this._joinWait = setTimeout(async () => {
      const id = this.item.id;
      const res = await this.run(() => store.joinable(id, q.trim()));
      if (res && this.joining && this.item?.id === id) this.joining = { q: q.trim(), items: res.items || [], pick: null };
    }, wait);
  }

  async joinWith(b) {
    const res = await this.run(() => store.join(this.item.id, b.id));
    if (!res) return;
    this.joining = null;
    toast(t('join.done'));
    go((b.kind === 'project' ? '/p/' : '/i/') + b.id);
  }

  // Give back what a linked server handed over, with the reason.
  async handBackLink(e) {
    e.preventDefault();
    const why = e.target.why.value.trim();
    if (!why) return;
    if (!await this.run(() => store.handBackLink(this.item.id, why))) return;
    toast(t('item.handed_back'));
    await this.reload();
  }

  comment(c) {
    return html`
      <div class="comment ${c.ai ? 'by-ai' : ''} ${c.new ? 'is-new' : ''}">
        <div class="comment-head"><b>${c.agent || who(c.from) || c.author_name}</b>${c.agent ? html` <span class="chip agent-of">${t('comment.agent_of', { name: who(c.from) })}</span>` : nothing} <span>${fmtTime(c.ts)}</span>
          ${c.outcome ? html`<span class="chip unblocked">${t('link.outcome.' + c.outcome)}</span>` : nothing}
          ${c.viewer && c.topic ? html`<span class="chip waits">${c.status === 'decided' ? t('share.proposes_answer') : t('share.proposes_ask')}</span>` : nothing}
          ${c.status && !c.viewer ? html`<span class="chip agent-status" data-status=${c.status}>${t('agents.status.' + c.status)}</span>` : nothing}
          ${c.viewer && c.topic && !c.deleted && !this.item.read_only ? html`<button class="link" title=${t('share.use_hint')} @click=${(e) => this.useProposal(e, c)}>${t('share.use')}</button>` : nothing}
          ${c.viewer && !c.deleted && !this.item.read_only ? html`<button class="chip agent-sees ${(this.item.agent_sees || []).includes(c.id) ? 'on' : ''}" aria-pressed=${(this.item.agent_sees || []).includes(c.id) ? 'true' : 'false'}
            title=${t((this.item.agent_sees || []).includes(c.id) ? 'share.agent_sees_hint' : 'share.agent_blind_hint')} @click=${() => this.showToAgents(c)}>${t((this.item.agent_sees || []).includes(c.id) ? 'share.agent_sees' : 'share.agent_blind')}</button>` : nothing}
          ${c.deleted || this.item.read_only ? nothing : html`<button class="link" @click=${() => this.makeAction(c)}>${t('thread.make_action')}</button>`}
          ${c.deleted || !c.markdown ? nothing : copyButton(c.markdown, 'small')}</div>
        ${c.deleted ? html`<p class="empty">${t('thread.deleted')}</p>` : html`<div class="body" .innerHTML=${c.body_html}></div>`}
      </div>`;
  }

  // The decisions an agent's work needs (the server says which comments
  // belong to which, and where each stands): the question, what was asked
  // back and answered, and a field to ask back or to decide.
  // The first line of a comment of this thread: what a notice is about.
  said(id) {
    const c = (this.comments || []).find((x) => x.id === id);
    return c && !c.deleted ? (c.body || '').trim().split('\n')[0].slice(0, 240) : '';
  }

  // How many decisions wait for the user's word.
  verdicts() {
    return (this.comments || []).filter((c) => c.decision && c.decision.open && c.decision.waits).length;
  }

  // The tasks an agent put into the inbox because this work cannot go on
  // before them: where each stands, and with whom.
  needs() {
    const list = this.item.needs || [];
    if (!list.length) return nothing;
    const open = list.filter((n) => n.need === 'open').length;
    return html`
      <section class="needs">
        <h2>${t('needs.title')} <span class="count">${open ? t('needs.open', { n: open, of: list.length }) : t('needs.none_open')}</span></h2>
        ${list.map((n) => html`
          <div class="row">
            <span class="mark" data-kind=${n.kind} data-state=${n.state}></span>
            <a class="row-main" href=${'i/' + n.id}><span class="title">${n.title}</span>
              <span class="meta"><span class="chip ${n.need === 'open' ? 'waits' : 'finished'}">${n.need === 'done' ? t('needs.state.done') : n.need === 'dropped' ? t('needs.state.dropped') : t('needs.state.open')}</span>${stateChip(n.state)}${n.owner ? html`<span class="chip">${who(n.owner)}</span>` : nothing}</span></a>
          </div>`)}
      </section>`;
  }

  decisions() {
    const all = this.comments || [];
    const heads = all.filter((c) => c.decision);
    if (!heads.length) return nothing;
    const open = heads.filter((c) => c.decision.open).length;
    return html`
      <section class="decisions">
        <h2>${t('decisions.title')} ${open ? html`<span class="chip waiting">${t('decisions.open', { n: open })}</span>` : nothing}</h2>
        ${heads.map((h) => {
          const d = h.decision;
          const entries = all.filter((c) => c.in_decision && c.topic === d.key);
          return html`
            <details class="decision ${d.open ? 'open' : 'decided'} ${entries.some((c) => c.new) ? 'has-new' : ''}" ?open=${d.open || entries.some((c) => c.new)}>
              <summary><b>${d.key}</b>
                <span class="chip ${d.open ? (d.waits ? 'waiting' : '') : 'unblocked'}">${d.open ? (this.item.read_only ? t('share.waits_owner', { name: who('@' + this.item.shared_by) }) : d.waits ? t('decisions.yours') : t('decisions.theirs')) : t('agents.status.decided')}</span></summary>
              ${entries.map((c) => this.comment(c))}
              ${d.open ? html`<form class="inline decide" @submit=${(e) => e.preventDefault()}>
                <textarea rows="1" placeholder=${t(this.item.read_only ? 'share.propose_say' : 'decisions.say')} aria-label=${t(this.item.read_only ? 'share.propose_say' : 'decisions.say')}></textarea>
                <button type="button" title=${t(this.item.read_only ? 'share.propose_hint' : 'decisions.ask_hint')} @click=${(e) => this.sayOn(e, d.key, false)}>${t(this.item.read_only ? 'share.propose_ask' : 'decisions.ask')}</button>
                <button type="button" class="primary" title=${t(this.item.read_only ? 'share.propose_hint' : 'decisions.decide_hint')} @click=${(e) => this.sayOn(e, d.key, true)}>${t(this.item.read_only ? 'share.propose_answer' : 'decisions.decide')}</button>
              </form>` : nothing}
            </details>`;
        })}
      </section>`;
  }

  // What someone the item is shared with proposed under a decision is put
  // into that decision's field: the owner sends it, as it is or reworded,
  // as a question back or as the verdict.
  // An entry of someone the item is shared with is shown to agents only
  // when the owner says so, entry by entry.
  async showToAgents(c) {
    const on = (this.item.agent_sees || []).includes(c.id);
    if (await this.run(async () => { await store.showToAgents(this.item.id, c.id, on); return true; })) this.reload();
  }

  useProposal(e, c) {
    const input = e.target.closest('details')?.querySelector('form textarea');
    if (!input) return;
    input.value = c.body;
    input.focus();
  }

  async sayOn(e, key, verdict) {
    const input = e.target.form.querySelector('textarea');
    const text = input.value.trim();
    if (!text) { input.focus(); return; }
    if (this.sending) return;
    this.sending = true;
    try {
      await this.run(async () => {
        this.afterComment(await store.comment(this.item, this.withMentions(text), verdict ? { topic: key, status: 'decided' } : { topic: key }));
        input.value = '';
      });
    } finally {
      this.sending = false;
    }
  }

  // A question to the model, in the thread: an entry that begins with "@ai",
  // or with "@notes" for an answer from the notes. The question is stored at
  // once; the answer comes when the model has it, and the page looks for it
  // meanwhile.
  async askAI(input) {
    const text = input.value.trim();
    if (!text || this.aiWait) return;
    const id = this.item.id;
    const started = Date.now() - 2000;
    const res = await this.run(() => store.askAI(id, text));
    if (!res) return;
    input.value = '';
    this.aiWait = res.model;
    await this.reload();
    for (let i = 0; i < 70 && this.aiWait && this.isConnected && this.itemId === id; i++) {
      await new Promise((r) => setTimeout(r, 2500));
      await this.reload();
      if ((this.comments || []).some((c) => c.ai && new Date(c.ts) > started)) break;
    }
    this.aiWait = '';
  }

  async addComment(e) {
    e.preventDefault();
    const input = e.target.querySelector('textarea');
    if (!input.value.trim()) return;
    if (/^@(ai|notes)(?![\p{L}\p{N}_-])/iu.test(input.value.trim()) && store.me.ai?.on) return this.askAI(input);
    // One entry is written once: a second Enter while the first is on its
    // way does nothing, and the same text sent again after a failure whose
    // answer was lost goes under the same id, which the server knows.
    if (this.sending) return;
    this.sending = true;
    try {
      await this.run(async () => {
        // What was picked belongs to this entry: taken now, so that a link
        // picked for the next one while this is on its way is not lost.
        const text = await this.linked(this.commentText(input));
        this.crefs = null;
        const key = this.item.id + '\n' + text;
        if (this.unsent?.key !== key) this.unsent = { key, id: store.newOpID() };
        this.afterComment(await store.comment(this.item, text, null, this.unsent.id));
        this.unsent = null;
        input.value = '';
      });
    } finally {
      this.sending = false;
    }
  }

  async makeAction(c) {
    const it = this.item;
    const project = it.kind === 'project' ? it.id : it.project || '';
    // The entry's first line is the title, to be reworded; the whole entry
    // is the action's text, so that whoever does it has what was said. The
    // new action is opened: it still needs its wording and who does it.
    const body = c.body.trim();
    const title = body.split('\n')[0].replace(/^[#>*\-\s]+/, '').slice(0, 200);
    const res = await this.run(() => store.create(it.space, { kind: 'action', title, body: body === title ? '' : body, project, derived_from: [it.id] }));
    const made = res?.ops?.[0]?.item;
    if (!made) return;
    toast(t('thread.action_created'));
    go('/i/' + made);
  }

  // ---- rendering ----

  // multi: a list of things an item points at. What is chosen shows as
  // chips with a ×, and a select adds one more.
  multi(label, chosen, candidates, href, set, add, about) {
    const ids = chosen.map((x) => x.id);
    const more = candidates.filter((c) => !ids.includes(c.id));
    return html`<div class="field stack" title=${about || ''}><label>${label}</label>
      ${chosen.length ? html`<div class="chips">${chosen.map((x) => html`
        <span class="chip picked"><a href=${href + x.id}>${x.title}</a>
          <button class="x" aria-label=${t('action.remove')} @click=${() => set(ids.filter((i) => i !== x.id))}>×</button></span>`)}</div>` : nothing}
      ${more.length || !chosen.length ? html`
        <select @change=${(e) => { const v = e.target.value; e.target.value = ''; if (v) set([...ids, v]); }}>
          <option value="">${add}</option>
          ${more.map((c) => html`<option value=${c.id}>${c.title}</option>`)}
        </select>` : nothing}</div>`;
  }

  // The areas of an item are stored as the first and the others.
  async setAreas(ids) {
    const res = await this.run(() => store.patch(this.item, { area: ids[0] || '', more_areas: ids.slice(1) }));
    if (res) this.saved = (this.saved || 0) + 1;
  }

  fields() {
    const it = this.item;
    const o = it.options;
    const space = store.space(it.space);
    const f = (key, input) => html`<div class="field"><label>${t('field.' + key)}</label>${input}</div>`;
    const members = (space?.members || []).map((m) => ({ id: m, title: m }));
    // Groups, each closed by a thin line: where it belongs; where, how long
    // and with how much energy it is done; who; when.
    const groups = [[], [], [], [], []];
    const [belongs, doing, who, when, extra] = groups;
    if ((it.kind === 'action' || it.kind === 'note') && !it.docs) {
      belongs.push(f('project', html`${select(o.projects, it.project, (v) => this.set('project', v), t('option.no_project'))}
        ${this.naming ? html`<form class="inline new-project" @submit=${(e) => this.newProject(e)}>
          <input type="text" name="title" maxlength="200" placeholder=${t('item.new_project_name')} aria-label=${t('item.new_project_name')}
            @keydown=${(e) => { if (e.key === 'Escape') { this.naming = false; this.requestUpdate(); } }}>
          <button>${t('action.add')}</button></form>`
        : html`<button class="link" title=${t('item.new_project_hint')} @click=${async () => { this.naming = true; this.requestUpdate(); await this.updateComplete; this.querySelector('.new-project input')?.focus(); }}>${t('item.new_project')}</button>`}`));
    }
    if ((it.kind === 'action' || it.kind === 'note') && it.project) {
      // One action, done once, that is a next action for other projects
      // too; or one note that is listed with other projects too.
      belongs.push(this.multi(t('item.also_for'), it.also_for_list, o.projects.filter((p) => p.id !== it.project), 'p/',
        (ids) => this.set('also_for', ids), t('option.add_also_for'), t(it.kind === 'note' ? 'item.also_for_about_note' : 'item.also_for_about')));
    }
    if (it.kind === 'project') {
      belongs.push(f('parent', select(o.projects.filter((p) => p.id !== it.id), it.parent, (v) => this.set('parent', v), t('option.none'))));
      // Projects whose work also serves this one: it moves with them.
      belongs.push(this.multi(t('item.builds_on'), it.foundations, o.projects.filter((p) => p.id !== it.id), 'p/',
        (ids) => this.set('builds_on', ids), t('option.add_builds_on'), t('item.builds_on_about')));
    }
    if (it.kind === 'area') {
      // An area may lie in another one: Work › Network.
      belongs.push(html`<div class="field"><label>${t('field.parent_area')}</label>
        ${select(o.areas.filter((x) => x.id !== it.id && !x.title.startsWith(o.areas.find((y) => y.id === it.id)?.title + ' › ')), it.parent, (v) => this.set('parent', v), t('option.none'))}</div>`);
    }
    if (['action', 'project', 'note'].includes(it.kind) && !it.docs) {
      // Every area it is in; the first is the one lists show it under.
      belongs.push(this.multi(t('field.area'), it.areas, o.areas, 'i/',
        (ids) => this.setAreas(ids), t('option.add_area')));
    }
    const elsewhere = store.me.spaces.filter((sp) => sp.id !== it.space && (!sp.docs || it.kind === 'note'));
    if (it.kind !== 'area' && elsewhere.length) {
      belongs.push(html`<div class="field"><label>${t('item.space')}</label>${select(elsewhere.map((sp) => ({ id: sp.id, title: sp.id === store.me.user.id ? t('clarify.opt.personal') : sp.name })), '',
        (v) => this.moveTo(v, false), it.space === store.me.user.id ? t('clarify.opt.personal') : it.space_name)}</div>`);
    }
    if (['capture', 'action', 'project', 'note', 'area'].includes(it.kind)) {
      // What may leave. The four names, the tier that holds and the reason
      // come from the server.
      const r = it.restriction;
      belongs.push(html`<div class="field stack" title=${t('hint.restrict')}><label>${t('field.restrict')}</label>
        ${chips(it.kind === 'area' ? r.options.filter((o) => o.value !== 'private') : r.options, [it.restrict || ''], (v) => this.setRestrict(v))}
        ${r.reason ? html`<span class="tier-why">${r.reason}</span>` : nothing}
        ${r.tier === 'private' ? html`<span class="tier-why">${t('restrict.private_pin')}</span>` : nothing}</div>`);
    }
    if (it.kind === 'note') {
      belongs.push(html`<div class="field" title=${t('note.confidential_hint')}><label>${t('note.confidential')}</label>
        <div class="tick"><label class="check"><input type="checkbox" .checked=${!!it.confidential} @change=${(e) => this.setConfidential(e.target.checked)}>
          <span>${t('note.confidential_short')}</span></label></div></div>`);
      belongs.push(html`<div class="field" title=${t(it.shared ? 'note.on_inbox_all_hint' : 'note.on_inbox_hint')}><label>${t('note.on_inbox')}</label>
        <div class="tick"><label class="check"><input type="checkbox" .checked=${!!it.on_inbox} @change=${(e) => this.setOnInbox(e.target.checked)}>
          <span>${t(it.shared ? 'note.on_inbox_all' : 'note.on_inbox_short')}</span></label></div></div>`);
    }
    if (it.kind === 'action') {
      doing.push(f('context', chips(o.contexts, it.context, (v) => this.set('context', v === it.context ? '' : v))));
      doing.push(f('time', chips(TIMES, it.time, (v) => this.set('time', v === it.time ? '' : v))));
      doing.push(f('energy', chips(ENERGIES, it.energy, (v) => this.set('energy', v === it.energy ? '' : v))));
      if (space?.kind === 'shared') {
        who.push(f('owner', select(members, it.owner, (v) => this.set('owner', v), t('option.anyone'))));
      }
      who.push(f('waiting_on', html`<input type="text" .value=${it.waiting_on || ''} list="people"
        @change=${(e) => this.set('waiting_on', e.target.value.trim())}>
        <datalist id="people">${[...(it.give_agents || []), ...(it.handed_to ? [] : (store.me.users || []).map((n) => '@' + n)), ...(o.people || [])].map((p) => html`<option value=${p}></option>`)}</datalist>`));
      // Whom it is done with or at: the supplier to call, the office to write to.
      who.push(html`<div class="field" title=${t('contact.field_hint')}><label>${t('contact.field')}</label>
        <gtd-contact-pick .value=${it.contact || ''} @pick=${(e) => this.set('contact', e.detail)}></gtd-contact-pick></div>`);
      // What it could wait for: the open actions and the projects of its
      // space, found by typing, since a list of all of them is too long.
      const q = (this.blockFind || '').trim().toLowerCase();
      const taken = (x) => x.id === it.id || (it.blocked_by || []).includes(x.id) || x.id === it.project;
      const candidates = !q ? [] : [...o.actions.map((x) => ({ ...x, kind: 'action' })), ...o.projects.map((x) => ({ ...x, kind: 'project' }))]
        .filter((x) => !taken(x) && (x.title || '').toLowerCase().includes(q)).slice(0, 8);
      // One line of what was found: the title, and what kind of thing it is.
      const pickRow = (x) => html`<button type="button" @click=${async () => { this.blockFind = ''; await this.set('blocked_by', [...(it.blocked_by || []), x.id]); }}>
        <span><span class="kind">${t('kind.' + x.kind)}</span>${x.title}</span></button>`;
      // … and what the search finds by meaning, for when the words are not
      // the title's: open actions and projects of this space only.
      const alike = !q || this.blockAlike?.q !== q ? [] : this.blockAlike.hits
        .filter((x) => !taken(x) && !candidates.some((c) => c.id === x.id)).slice(0, 8 - Math.min(candidates.length, 5));
      who.push(html`<div class="field stack"><label>${t('field.blocked_by')}</label>
        ${it.blockers.length ? html`<div class="chips">${it.blockers.map((b) => html`
          <span class="chip ${['done', 'dropped', 'trashed'].includes(b.state) ? 'finished' : 'waits'}">
            ${b.kind === 'project' ? html`<span class="kind">${t('kind.project')}</span> ` : nothing}<a href=${(b.kind === 'project' ? 'p/' : 'i/') + b.id}>${b.title}</a>${b.owner ? ` (${b.owner})` : ''}
            <button class="x" aria-label=${t('action.remove')}
              @click=${() => this.set('blocked_by', it.blocked_by.filter((x) => x !== b.id))}>×</button></span>`)}</div>` : nothing}
        <div class="block-wrap">
          <input type="text" class="block-find" autocomplete="off" placeholder=${t('option.add_blocker')} aria-label=${t('option.add_blocker')} .value=${this.blockFind || ''}
            @input=${(e) => { this.blockFind = e.target.value; this.requestUpdate(); this.findAlike(); }}
            @keydown=${(e) => { if (e.key === 'Escape') { this.blockFind = ''; this.requestUpdate(); } }}>
          ${q ? html`<div class="picker block-picks">
            ${candidates.map((x) => pickRow(x))}
            ${alike.length ? html`<span class="sep">${t('item.block_alike')}</span>${alike.map((x) => pickRow(x))}` : nothing}
            ${!candidates.length && !alike.length ? html`<span class="empty">${t(this.blockAlike?.q === q ? 'picker.empty' : 'item.block_searching')}</span>` : nothing}
          </div>` : nothing}
        </div></div>`);
    }
    if (['action', 'project', 'note'].includes(it.kind)) {
      when.push(f('defer_until', html`${dateField(it.defer_until, (v) => this.set('defer_until', v))}
        ${it.kind === 'note' ? nothing : timeField(it.defer_time, (v) => this.set('defer_time', v))}`));
    }
    if (it.kind === 'action' || it.kind === 'project') {
      when.push(f('target', dateField(it.target, (v) => this.set('target', v))));
      when.push(html`<div class="field" title=${t('hint.due')}><label>${t('item.due')}</label>
        ${dateField(it.due, (v) => this.set('due', v), [])}</div>`);
    }
    if (it.kind === 'action') {
      const weekdays = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
      const onDays = weekdays.filter((d) => (it.repeat || '').split(',').includes(d));
      const byDays = onDays.length > 0 || this.repeatDays;
      const monthDay = (it.repeat || '').startsWith('monthly:') ? it.repeat.slice(8) : '';
      const byMonthDay = !!monthDay || this.repeatMonthDay;
      const dayName = (i) => new Intl.DateTimeFormat(store.me.lang, { weekday: 'short' }).format(new Date(2024, 0, i + 1));
      when.push(html`<div class="field"><label>${t('field.repeat')}</label>
        ${select(['1d', '2d', '3d', '1w', '2w', '4w', '1m', '2m', '3m', '6m', '12m'].map((v) => ({ id: v, title: t('repeat.' + v) })).concat([{ id: 'days', title: t('repeat.days') }, { id: 'monthday', title: t('repeat.monthday') }]),
          byMonthDay ? 'monthday' : byDays ? 'days' : it.repeat || '',
          (v) => {
            this.repeatDays = v === 'days';
            this.repeatMonthDay = v === 'monthday';
            if (v === 'monthday') this.set('repeat', 'monthly:1');
            else if (v !== 'days') this.set('repeat', v);
            else this.requestUpdate();
          }, t('repeat.none'))}
        ${byMonthDay ? html`<label class="month-day">${t('repeat.monthday_on')}
          <input type="number" min="1" max="31" .value=${monthDay || '1'}
            @change=${(e) => { const n = Math.min(31, Math.max(1, parseInt(e.target.value, 10) || 1)); this.set('repeat', 'monthly:' + n); }}>
          <small>${t('repeat.monthday_hint')}</small></label>` : nothing}
        ${byDays ? chips(weekdays.map((d, i) => ({ value: d, text: dayName(i) })), onDays,
          (d) => this.set('repeat', weekdays.filter((x) => (x === d) !== onDays.includes(x)).join(','))) : nothing}
      </div>`);
    }
    if (it.templates.length) {
      extra.push(f('template', select(it.templates.map((x) => ({ id: x.key, title: x.label?.[store.me.lang] || x.key })), it.template,
        (v) => this.setTemplate(v), t('option.none'))));
    }
    for (const tf of it.template_def?.fields || []) {
      const v = it.fields?.[tf.key] || '';
      const setField = (x) => this.set('fields', { ...(it.fields || {}), [tf.key]: x });
      let input;
      if (tf.type === 'enum') input = chips(tf.options.map((x) => ({ value: x, text: x })), v, (x) => setField(x === v ? '' : x));
      else if (tf.type === 'date') input = dateField(v, setField);
      else input = html`<input type=${tf.type === 'number' ? 'number' : 'text'} step="any" .value=${v} @change=${(e) => setField(e.target.value.trim())}>`;
      extra.push(html`<div class="field"><label>${tf.label?.[store.me.lang] || tf.key}</label>${input}</div>`);
    }
    return groups.filter((g) => g.length).map((g) => html`<div class="group">${g}</div>`);
  }

  body() {
    const it = this.item;
    if (!this.editing) {
      // A note that follows a file elsewhere says so where Edit would be.
      const tr = it.tracked;
      const follows = tr && !tr.gone;
      return html`
        <div class="body item-body" .innerHTML=${it.body_html}></div>
        ${tr ? html`<p class="notice follows">
          ${follows ? t('docs.follows', { source: tr.source, path: tr.path }) : t('docs.followed', { source: tr.source, path: tr.path, date: fmtDate(tr.gone) })}
          <small>${[tr.commit ? t('docs.commit', { commit: tr.commit.slice(0, 8) }) : '', tr.remote || '',
            follows && tr.synced ? t('docs.synced', { when: fmtAgo(tr.synced) }) : ''].filter(Boolean).join(' · ')}</small></p>` : nothing}
        ${it.held_by ? html`<p class="notice held">✎ ${t('note.held_since', { name: it.held_by.name, time: fmtTime(it.held_by.since) })}</p>` : nothing}
        <div class="buttons">
          ${follows ? nothing : html`<button ?disabled=${!!it.held_by} @click=${() => this.startEdit()}>${t(it.body ? 'action.edit' : 'note.write')}</button>`}
          ${it.body && this.aiAllowed() && !it.confidential ? html`<button ?disabled=${this.asking} @click=${() => this.suggest()}
            title=${t('tasklines.hint', { model: store.me.ai.name })}>${this.asking ? t('tasklines.asking') : '✦ ' + t('tasklines.suggest')}</button>` : nothing}
          ${it.tasks ? html`<a class="button primary" href=${'process/' + it.id}>${t('note.process', { n: it.tasks })}</a>` : nothing}
          <label class="button">${icon.clip} ${t('note.attach')}<input type="file" multiple hidden @change=${(e) => this.attach(e)}></label>
          ${it.markdown ? copyButton(it.markdown) : nothing}
          ${it.kind === 'action' || it.kind === 'project' ? html`<button class=${this.noteFind ? 'on' : ''}
            @click=${async () => { this.noteFind = this.noteFind ? null : { found: [] }; await this.updateComplete; this.querySelector('.note-find input')?.focus(); }}>${t('note.attach_note')}</button>` : nothing}
        </div>
        ${this.noteFind ? html`<div class="note-find notice">
          <input type="search" placeholder=${t('note.attach_note_find')} @input=${(e) => this.findNote(e.target.value)}
            @keydown=${(e) => { if (e.key === 'Escape') { e.stopPropagation(); this.noteFind = null; } }}>
          <div class="chips">${(this.noteFind.found || []).map((n) => html`
            <button type="button" class="chip pick" @click=${() => this.attachNote(n)}>${n.title}</button>`)}
            ${this.noteFind.q && !(this.noteFind.found || []).length ? html`<span class="empty">${t('picker.empty')}</span>` : nothing}</div>
        </div>` : nothing}`;
    }
    const split = this.wide;
    const showArea = split || !this.showPreview;
    const showPreview = split || this.showPreview;
    return html`
      <div class="editor-wrap ${split ? 'split' : ''}">
        <textarea class="editor" rows="18" .value=${this.editText} ?hidden=${!showArea} spellcheck="true"
          @input=${() => this.onInput()} @paste=${(e) => this.onPaste(e)} @drop=${(e) => this.onDrop(e)}
          @dragover=${(e) => e.preventDefault()} @keydown=${(e) => this.onEditorKey(e)}></textarea>
        ${this.picks ? html`<div class="picker">
          ${this.picks.list.length ? this.picks.list.map((x) => html`
            <button type="button" @click=${() => this.pick(x)}>${x.title} <small>${t('kind.' + x.kind)}</small></button>`)
            : html`<span class="empty">${t('picker.empty')}</span>`}</div>` : nothing}
        ${showPreview ? html`<div class="body preview" .innerHTML=${this.preview || ''}></div>` : nothing}
      </div>
      <small>${t('note.editor_hint')}</small>
      <div class="buttons">
        <button class="primary" @click=${() => this.done()}>${t('note.done')}</button>
        ${split ? nothing : html`<button @click=${() => { this.showPreview = !this.showPreview; if (this.showPreview) this.refreshPreview(); }}>
          ${t(this.showPreview ? 'action.edit' : 'note.preview')}</button>`}
        <label class="button" title=${t('capture.camera')}>${icon.camera}<input type="file" accept="image/*" capture hidden @change=${(e) => this.attach(e)}></label>
        <label class="button" title=${t('capture.file')}>${icon.clip}<input type="file" multiple hidden @change=${(e) => this.attach(e)}></label>
        <button type="button" title=${t('note.link_hint')} @click=${() => this.linkHere()}>[[ ${t('note.link')}</button>
        <span class="save-state s-${this.saveState}">${t('note.' + this.saveState)}</span>
      </div>`;
  }

  related(key, list) {
    if (!list.length) return nothing;
    return html`<div class="related"><label>${t(key)}</label>
      ${list.map((x) => html`<a class="chip link" data-state=${x.state} href=${'i/' + x.id}>${x.title}</a>`)}</div>`;
  }

  // A confidential note behind its lock: the title, and where to open it.
  lockedPage(it) {
    return html`
      <article class="item kind-note locked">
        <div class="backline"><button class="back" @click=${() => back(this.home())}>‹ ${t('action.back')}</button></div>
        <header>
          <span class="kindline"><span class="chip">${t('kind.' + it.kind)}</span>${stateChip(it.state)}
            <span class="chip">${it.space_name}</span>${it.confidential ? html`<span class="chip confidential">${t('note.confidential')}</span>` : nothing}
            ${it.restriction.tier ? html`<span class="chip tier t-${it.restriction.tier}">${it.restriction.label}</span>` : nothing}</span>
          <h1 class="locked-title">${shown(it)}</h1>
        </header>
        ${store.me.pin ? html`
          <form class="notice unlock" @submit=${(e) => this.unlock(e)}>
            <span>${t(it.confidential ? 'note.locked_why' : 'restrict.locked_why')}</span>
            <input class="pin" type="text" name="note-code" inputmode="numeric" pattern="[0-9]*" autocomplete="off" autocorrect="off" spellcheck="false"
              data-lpignore="true" data-1p-ignore data-bwignore data-form-type="other" minlength="4" maxlength="8" required autofocus placeholder=${t('note.pin')}>
            <button type="submit" class="primary">${t('note.unlock')}</button>
          </form>` : html`<p class="notice">${t('note.locked_no_pin')} <a href="settings">${t('nav.settings')}</a></p>`}
      </article>`;
  }

  async unlock(e) {
    e.preventDefault();
    const input = e.target.querySelector('input[name=note-code]');
    if (await this.run(() => store.unlockNotes(input.value))) this.reload();
    else { input.value = ''; input.focus(); }
  }

  async lock() {
    await this.run(() => store.lockNotes());
    this.editing = false;
    this.reload();
  }

  // With Privacy on, an item that is not for other eyes shows no more than a
  // list would: the placeholder and its state. Display only.
  veiledPage(it) {
    return html`
      <article class="item kind-${it.kind} locked">
        <div class="backline"><button class="back" @click=${() => back(this.home())}>‹ ${t('action.back')}</button></div>
        <header>
          <span class="kindline"><span class="chip">${t('kind.' + it.kind)}</span>${stateChip(it.state)}
            <span class="chip">${it.space_name}</span></span>
          <h1 class="locked-title">${t('item.redacted')}</h1>
        </header>
        <p class="notice">${t('restrict.veiled_why')}</p>
      </article>`;
  }

  // "No sharing" keeps the item behind the PIN, so it needs one, like
  // marking a note confidential.
  setRestrict(tier) {
    if (tier === 'private' && !store.me.pin) {
      toast(t('note.locked_no_pin'), true);
      this.requestUpdate();
      return;
    }
    this.set('restrict', tier);
  }

  // Marking a note confidential needs a PIN to open it again with.
  setConfidential(on) {
    if (on && !store.me.pin) {
      toast(t('note.locked_no_pin'), true);
      this.requestUpdate();
      return;
    }
    this.set('confidential', on);
  }

  render() {
    const it = this.item;
    if (!it) return nothing;
    if (it.read_only) return this.sharedPage(it);
    const editable = it.kind !== 'capture';
    if (veiled(it)) return this.veiledPage(it);
    if (it.locked) return this.lockedPage(it);
    return html`
      <article class="item kind-${it.kind} ${this.editing ? 'editing' : ''}">
        <div class="backline"><button class="back" @click=${() => back(this.home())}>‹ ${t('action.back')}</button>
          ${this.saved ? html`<span class="save-state s-saved flash" data-n=${this.saved} @animationend=${() => { this.saved = 0; }}>${t('note.saved')}</span>` : nothing}
          ${this.moreButton(it)}</div>
        <header>
          <span class="meta">
            <span class="chip">${t('kind.' + it.kind)}</span>${it.state === 'waiting' && it.waiting_on && it.signal
              ? html`<span class="chip state s-waiting">${t('item.waiting_for', { name: it.waiting_on })}</span>` : it.state === 'waiting' && it.waiting_on
              ? html`<a class="chip state s-waiting" href=${'people/' + encodeURIComponent(it.waiting_on)} title=${t('people.open', { name: it.waiting_on })}>${t('item.waiting_for', { name: it.waiting_on })}</a>` : stateChip(it.state)}
            <span class="chip">${it.space_name}</span>
            ${it.confidential ? html`<span class="chip confidential">${t('note.confidential')}</span>` : nothing}
            ${it.restriction.tier ? html`<span class="chip tier t-${it.restriction.tier}" title=${it.restriction.reason || ''}>${it.restriction.label}</span>` : nothing}
            ${it.pin ? html`<button class="link" @click=${() => this.lock()}>${t('note.lock_now')}</button>` : nothing}
            ${it.generated ? html`<span class="chip generated" title=${t('item.generated_hint')}>✦ ${t('item.generated')}</span>` : nothing}
            ${it.deferred ? html`<span class="chip deferred">${t('item.deferred', { date: it.defer_until + (it.defer_time ? ', ' + it.defer_time : '') })}</span>` : nothing}
            ${it.rollup && it.state === 'active' && !it.rollup.alive ? rests(it.rollup) : nothing}
          </span>
          ${this.upLink()}
          <input class="title" type="text" .value=${it.title} aria-label=${t('field.title')} ?readonly=${!!it.tracked && !it.tracked.gone}
            @change=${(e) => e.target.value.trim() && this.set('title', e.target.value.trim())}>
          <div class="buttons">
            ${it.kind === 'capture' && it.state === 'inbox' ? html`<a class="button primary" href=${'clarify?item=' + it.id}>${t('inbox.clarify')}</a>` : nothing}
            ${it.kind === 'project' ? html`<a class="button primary" href=${'p/' + it.id}>${t('plan.open')}</a>` : nothing}
            ${it.transitions.filter((s) => !this.tucked(it, s)).map((s) => html`
              <button @click=${() => this.move(s)}>${this.moveLabel(s)}</button>`)}
            ${it.kind === 'note' && it.state !== 'trashed' ? html`<button @click=${() => this.fork()}>${t('note.fork')}</button>` : nothing}
            ${it.kind === 'note' && it.state !== 'trashed' ? html`<button title=${t('note.new_action_hint')} @click=${() => this.actionFrom()}>${t('note.new_action')}</button>` : nothing}
            ${it.kind === 'area' && it.state !== 'trashed' ? html`<button class=${this.areaSettings ? 'on' : ''} title=${t('area.settings_hint')}
              aria-expanded=${this.areaSettings ? 'true' : 'false'} @click=${() => { this.areaSettings = !this.areaSettings; }}>${t('nav.settings')}</button>` : nothing}
            ${it.kind === 'area' && it.default_area ? html`<span class="chip">${t('area.default_chip')}</span>` : nothing}
            ${(it.give_agents || []).map((name) => html`<button title=${t('item.give_agent_hint', { name })} @click=${() => this.giveAgent(name)}>${t('item.give_agent', { name })}</button>`)}
            ${(it.project_agents || []).map((name) => html`<button title=${t('item.project_agent_hint', { name })} @click=${() => this.projectToAgent(name)}>${t('item.give_agent', { name })}</button>`)}
          </div>
        </header>
        ${it.state === 'trashed' ? html`<p class="notice">${t('item.in_trash')}${it.expunges ? ' ' + t('item.expunges', { date: fmtDate(it.expunges) }) : ''}</p>` : nothing}
        ${this.proposals?.length ? html`<div class="notice proposals">
          <label>${t('tasklines.title')}</label>
          ${this.proposals.map((l) => html`
            <label class="check"><input type="checkbox" .checked=${l.on} @change=${(e) => { l.on = e.target.checked; this.requestUpdate(); }}>
              <span><b>${l.who === 'me' ? t('tasklines.me') : l.who || t('tasklines.open')}:</b> ${l.text}
                <small>“${l.quote}”</small></span></label>`)}
          <div class="buttons"><button class="primary" @click=${() => this.addProposals()}>${t('tasklines.add')}</button>
            <button @click=${() => { this.proposals = null; }}>${t('action.cancel')}</button></div></div>` : nothing}
        ${this.moving ? html`<p class="notice moving">
          <span>${t(this.moving.count > 1 ? 'move.confirm_many' : 'move.confirm_one', { n: this.moving.count, space: this.moving.space, members: this.moving.members.join(', ') })}
            ${this.moving.attachments ? ' ' + t('move.attachments') : ''}</span>
          <button class="primary" @click=${() => this.moveTo(this.moving.id, true)}>${t('move.do')}</button>
          <button @click=${() => { this.moving = null; }}>${t('action.cancel')}</button></p>` : nothing}
        ${it.delegated_by && it.owner === store.me.user.id && !['done', 'dropped', 'trashed'].includes(it.state) ? html`
          <form class="notice handback" @submit=${(e) => this.handBack(e)}>
            <span>${t('item.delegated_to_you', { name: it.delegated_by })}</span>
            <input type="text" name="why" required placeholder=${t('item.handback_why')}>
            <button type="submit">${t('item.handback')}</button>
          </form>` : nothing}
        ${it.hand_back ? html`
          <form class="notice handback" @submit=${(e) => this.handBackLink(e)}>
            <span>${t('item.delegated_to_you', { name: who(it.from_link) })} ${t('item.handover_thread')}</span>
            <input type="text" name="why" required placeholder=${t('item.handback_why')}>
            <button type="submit">${t('item.handback')}</button>
          </form>` : nothing}
        ${it.can_join ? html`
          <p><button class=${this.joining ? 'on' : ''} title=${t('join.hint')} @click=${async () => {
            this.joining = this.joining ? null : { q: '', items: [] };
            if (this.joining) { this.findJoin('', 0); await this.updateComplete; this.querySelector('.join-with input')?.focus(); }
          }}>${t('join.open')}</button></p>` : nothing}
        ${it.can_join && this.joining ? html`<div class="add-existing join-with notice">
          <small>${t('join.hint')}</small>
          <input type="search" placeholder=${t('join.find')} @input=${(e) => this.findJoin(e.target.value)}
            @keydown=${(e) => { if (e.key === 'Escape') { e.stopPropagation(); this.joining = null; } }}>
          ${this.joining.pick ? html`<p class="join-confirm">
            <span>${t('join.confirm', { title: this.joining.pick.title })}</span>
            <button class="primary" @click=${() => this.joinWith(this.joining.pick)}>${t('join.pick')}</button>
            <button @click=${() => { this.joining = { ...this.joining, pick: null }; }}>${t('action.cancel')}</button></p>` : nothing}
          ${this.joining.pick ? nothing : html`<div @click=${{ capture: true, handleEvent: (e) => {
            // A click anywhere on an entry chooses it: it does not open it.
            const at = e.target.closest('.row');
            if (!at || e.target.closest('button')) return;
            e.preventDefault(); e.stopPropagation();
            const b = this.joining.items.find((x) => x.id === at.dataset.id);
            if (b) this.joining = { ...this.joining, pick: b };
          } }}>${this.joining.items.map((b) => row(b, { state: true, href: (b.kind === 'project' ? '/p/' : '/i/') + b.id,
            actions: html`<button @click=${(e) => { e.preventDefault(); e.stopPropagation(); this.joinWith(b); }}>${t('join.pick')}</button>` }))}</div>`}
          ${this.joining.items.length ? nothing : html`<span class="empty">${t('picker.empty')}</span>`}
        </div>` : nothing}
        ${it.joined_with ? html`<p class="notice">${t('join.joined')} <a href=${(it.joined_with.kind === 'project' ? 'p/' : 'i/') + it.joined_with.id}>${it.joined_with.title}</a></p>` : nothing}
        ${(it.shared_with || []).length ? html`<p class="notice from-others">
          <span>${t('join.shared', { name: it.shared_with.map((n) => who(n)).join(', ') })}</span>
          <button @click=${async () => { if (await this.run(() => store.unjoin(it.id))) { toast(t('join.stopped')); this.reload(); } }}>${t('join.stop')}</button></p>` : nothing}
        ${this.sharingNotice(it)}
        ${it.needed_for_item && !['done', 'dropped', 'trashed'].includes(it.state) ? html`<p class="notice from-others">
          <span>${t('needs.for', { agent: it.needed_by || t('needs.an_agent') })} <a href=${'i/' + it.needed_for_item.id}>${it.needed_for_item.title}</a></span>
          <button title=${t('needs.untie_hint')} @click=${async () => { if (await this.set('needed_for', '')) { toast(t('needs.untied')); this.reload(); } }}>${t('needs.untie')}</button></p>` : nothing}
        ${it.from_link && !it.hand_back ? html`<p class="notice">${t(it.taken_back ? 'item.taken_from_you' : 'item.delegated_to_you', { name: who(it.from_link) })}</p>` : nothing}
        ${(it.notices || []).slice(-1).filter((n) => !(it.back && n.type.startsWith('agent_'))).map((n) => html`<p class="notice from-others">
          <span><b>${t('notification.' + n.type)}</b>${n.from ? ' · ' + who(n.from) : ''} · ${fmtTime(n.ts)}${
            it.notices.length > 1 ? ' · ' + t('inbox.notices', { n: it.notices.length }) : ''}${
            n.type.startsWith('agent_') && this.said(n.comment) ? html`<span class="back-line">${this.said(n.comment)}</span>` : nothing}</span>
          ${it.notice_holds ? html`<button title=${t('followup.hint')} @click=${() => this.followUp()}>${t('followup.make')}</button>` : html`<button @click=${async () => { await this.run(async () => { for (const x of it.notices) await store.dismiss(x.seq); }); back('/inbox'); }}>${t('action.dismiss')}</button>`}</p>`)}
        ${it.back ? html`<p class="notice came-back back-${it.back}">
          <span><b>${t('back.' + it.back)}</b>${it.back_from ? ' · ' + who(it.back_from) : ''} · ${fmtTime(it.back_line_at || it.back_at)}
            ${it.back_line ? html`<span class="back-line">${it.back_line}</span>` : nothing}
            <span class="back-note">${t('back_note.' + it.back)}${this.verdicts() ? html` <a href="#" @click=${(e) => { e.preventDefault(); this.renderRoot.querySelector('.decisions')?.scrollIntoView({ behavior: 'smooth' }); }}>${t('back.decisions', { n: this.verdicts() })}</a>` : nothing}</span></span>
          ${it.back === 'needs_you' ? html`<button title=${t('followup.hint')} @click=${() => this.followUp()}>${t('followup.make')}</button>` : nothing}
          ${!it.notice_holds && (it.notices || []).some((n) => n.type.startsWith('agent_')) ? html`<button @click=${async () => { await this.run(async () => { for (const x of it.notices) await store.dismiss(x.seq); }); this.reload(); }}>${t('action.dismiss')}</button>` : nothing}</p>` : nothing}
        ${it.handed_to && ['done', 'dropped', 'trashed'].includes(it.state) ? html`<p class="notice">${t('item.delegated_closed', { name: who(it.handed_to) })}</p>` : nothing}
        ${it.handed_to && !this.taking && !['done', 'dropped', 'trashed'].includes(it.state) ? html`<p class="notice from-others">
          <span>${t('item.delegated_by_you', { name: who(it.handed_to) })} ${t('item.handover_thread')}</span>
          <button @click=${async () => { this.taking = true; await this.updateComplete; this.querySelector('form.takeback input')?.focus(); }}>${t('item.take_back')}…</button>
          <label class="check" title=${t('join.close_with_hint')}><input type="checkbox" .checked=${!!it.close_with}
            @change=${async (e) => { await this.run(() => store.closeWith(it.id, e.target.checked)); this.reload(); }}><span>${t('join.close_with')}</span></label></p>` : nothing}
        ${it.handed_to && this.taking && !['done', 'dropped', 'trashed'].includes(it.state) ? html`
          <form class="notice handback takeback" @submit=${async (e) => {
            e.preventDefault();
            if (await this.run(() => store.takeBack(it.id, e.target.note.value.trim()))) { this.taking = false; toast(t('item.taken_back', { name: who(it.handed_to) })); this.reload(); }
          }}>
            <span>${t('item.take_back_ask', { name: who(it.handed_to) })}</span>
            <input type="text" name="note" maxlength="2000" placeholder=${t('item.take_back_note', { name: who(it.handed_to) })}
              @keydown=${(e) => { if (e.key === 'Escape') { e.stopPropagation(); this.taking = false; } }}>
            <button type="submit" class="primary">${t('item.take_back')}</button>
            <button type="button" @click=${() => { this.taking = false; }}>${t('action.cancel')}</button>
          </form>` : nothing}
        ${it.delegated_by === store.me.user.id && it.owner !== store.me.user.id ? html`
          <p class="notice">${t('item.delegated_by_you', { name: it.owner })}</p>` : nothing}
        ${editable ? this.coach(it) : nothing}
        ${contactCard(it.contact_card, true)}
        ${it.warnings.length ? html`<ul class="warnings">${it.warnings.map((w) => html`<li>
          <span>${t('warning.short.' + w.Type, { other: w.other_title || '', date: fmtDate(w.other_target), own: fmtDate(it.target) })}</span>
          ${w.other_target ? html`<button @click=${() => this.set('target', w.other_target)}>${t('warning.fix', { date: fmtDate(w.other_target) })}</button>` : nothing}</li>`)}</ul>` : nothing}

        <div class="item-cols">
        <div class="item-main">
        ${this.body()}
        ${it.about && !this.editing ? html`
          <details class="about-project" open>
            <summary>${t('item.about_project')} <a href=${'p/' + it.about.id}>${it.about.title}</a></summary>
            ${it.about.body_html ? html`<div class="body" .innerHTML=${it.about.body_html}></div>` : nothing}
            ${(it.about.notes || []).length ? html`<div class="related"><label>${t('item.about_notes')}</label>
              ${it.about.notes.map((n) => html`<a class="chip link" data-state=${n.state} href=${'i/' + n.id}>${n.title}</a>`)}
              ${it.about.more ? html`<a class="chip" href=${'p/' + it.about.id}>${t('prep.more', { n: it.about.more })}</a>` : nothing}</div>` : nothing}
          </details>` : nothing}
        ${editable && !this.editing ? this.growing(it) : nothing}
        ${it.kind === 'area' && this.areaSettings && it.state === 'active' ? html`
          <div class="notice default-area">
            <label class="check"><input type="checkbox" .checked=${!!it.default_area} @change=${(e) => this.setDefault(e.target.checked)}>
              <span>${t('area.default')}<br><small>${t('area.default_hint')}</small></span></label>
          </div>` : nothing}
        ${it.kind === 'area' && this.areaSettings && it.state !== 'trashed' && it.options.areas.some((x) => x.id !== it.id) ? html`
          <form class="notice handback merge-area" @submit=${(e) => this.mergeInto(e)}>
            <span>${t('area.merge')}</span>
            <select name="into" required><option value="">${t('area.merge_pick')}</option>
              ${it.options.areas.filter((x) => x.id !== it.id).map((x) => html`<option value=${x.id}>${x.title}</option>`)}</select>
            <button type="submit">${t('area.merge_do')}</button>
            <small>${t('area.merge_hint')}</small>
          </form>` : nothing}
        ${it.kind === 'area' && (this.areaSettings || it.carried_at) && it.state !== 'trashed' ? html`
          <details class="carry" ?open=${!!it.carried_at}>
            <summary>${t('carry.title')}</summary>
            <p><small>${t('carry.about')}</small></p>
            <ol>
              <li><a class="button" href=${'api/v1/items/' + it.id + '/carry'} @click=${() => setTimeout(() => this.reload(), 2500)}>${t('carry.download')}</a></li>
              <li>${t('carry.there')}</li>
              <li><form class="inline" @submit=${(e) => this.carriedAway(e)}>
                <input type="text" name="receipt" required pattern="[0-9a-fA-F]{12}" maxlength="12" placeholder=${t('carry.receipt')} aria-label=${t('carry.receipt')} ?disabled=${!it.carried_at}>
                <input type="text" name="to" maxlength="60" placeholder=${t('carry.to')} aria-label=${t('carry.to')} ?disabled=${!it.carried_at}>
                <button type="submit" ?disabled=${!it.carried_at}>${t('carry.remove')}</button></form>
                <small>${it.carried_at ? t('carry.remove_hint') : t('carry.remove_first')}</small></li>
            </ol>
          </details>` : nothing}
        ${it.kind === 'area' ? html`
          <section class="area-open">
            <h2>${t('area.actions')} <span class="n">${(it.area_actions || []).length}</span>
              <a class="button" href=${'board?space=' + encodeURIComponent(it.space) + '&area=' + it.id}>${t('nav.board')}</a></h2>
            ${(it.area_actions || []).map((b) => row(b, { state: true }))}
            ${(it.area_actions || []).length ? nothing : html`<p class="empty">${t('area.no_actions')}</p>`}
            <h2>${t('area.projects')} <span class="n">${(it.area_projects || []).length}</span></h2>
            ${(it.area_projects || []).map((b) => row(b, { href: '/p/' + b.id, state: true }))}
            ${(it.area_projects || []).length ? nothing : html`<p class="empty">${t('areas.no_projects')}</p>`}
          </section>` : nothing}
        ${it.kind === 'project' ? html`
          <section class="area-open">
            <h2>${t('area.actions')} <span class="n">${(it.area_actions || []).length}</span></h2>
            ${(it.area_actions || []).map((b) => row(b, { state: true }))}
            ${(it.area_actions || []).length ? nothing : html`<p class="empty">${t('project.no_actions')}</p>`}
            ${(it.area_projects || []).length ? html`
              <h2>${t('project.subprojects')} <span class="n">${it.area_projects.length}</span></h2>
              ${it.area_projects.map((b) => row(b, { href: '/p/' + b.id, state: true }))}` : nothing}
            ${editable && !this.editing && !['done', 'dropped', 'trashed'].includes(it.state) ? html`
              <p><button class=${this.adding ? 'on' : ''} @click=${async () => {
                this.adding = this.adding ? null : { q: '', items: [] };
                if (this.adding) { this.findFits('', 0); await this.updateComplete; this.querySelector('.add-existing input')?.focus(); }
              }}>${t('project.add_existing')}</button></p>` : nothing}
            ${this.adding ? html`<div class="add-existing notice">
              <input type="search" placeholder=${t('project.add_find')} @input=${(e) => this.findFits(e.target.value)}
                @keydown=${(e) => { if (e.key === 'Escape') { e.stopPropagation(); this.adding = null; } }}>
              ${!this.adding.q && this.adding.items.length ? html`<small>${t('project.add_close')}</small>` : nothing}
              ${this.adding.items.map((b) => row(b, { state: true, href: (b.kind === 'project' ? '/p/' : '/i/') + b.id,
                actions: html`<button @click=${(e) => { e.preventDefault(); e.stopPropagation(); this.takeIn(b); }}>${t(b.kind === 'project' ? 'project.add_sub' : 'project.add_step')}</button>` }))}
              ${this.adding.items.length ? nothing : html`<span class="empty">${t(this.adding.q ? 'picker.empty' : 'project.add_none')}</span>`}
            </div>` : nothing}
          </section>` : nothing}

        ${this.editing ? nothing : (it.attachments || []).filter((a) => (a.mime || '').startsWith('image/') && !(it.body || '').includes('att:' + a.sha256)).map((a) => html`
          <a class="att-shown" href=${'api/v1/att/' + a.sha256} target="_blank" rel="noopener" title=${a.name}><img class="att" src=${'api/v1/att/' + a.sha256} alt=${a.name} loading="lazy"></a>`)}
        ${(it.attachments || []).filter((a) => (a.mime || '').startsWith('audio/')).map((a) => html`
          <audio class="att-audio" controls preload="none" src=${'api/v1/att/' + a.sha256} title=${a.name}></audio>
          ${store.me?.speech?.on && !this.editing && it.state !== 'trashed' ? html`<p class="att-speech"><button ?disabled=${this.transcribing === a.sha256} title=${t('item.transcribe_hint')}
            @click=${() => this.transcribe(a)}>${t(this.transcribing === a.sha256 ? 'item.transcribing' : 'item.transcribe')}</button></p>` : nothing}`)}
        ${(it.attachments || []).length ? html`<div class="related"><label>${t('item.attachments')}</label>
          ${it.attachments.map((a) => html`<span class="chip file"><a href=${'api/v1/att/' + a.sha256} target="_blank" rel="noopener">${a.name}</a>
            ${editable && !this.editing && it.state !== 'trashed' ? html`<button class="x" title=${t('item.detach')} aria-label=${t('item.detach')} @click=${() => this.detach(a)}>×</button>` : nothing}</span>`)}</div>` : nothing}
        ${(it.appointments || []).length ? html`<div class="related appts"><label>${t('plan.appointments')}</label>
          <ul>${it.appointments.map((e) => html`<li><b>${whenOf(e)}</b> ${e.title || t('day.untitled')} <span class="chip calendar">${e.calendar}</span></li>`)}</ul></div>` : nothing}
        ${this.related('item.sources', it.sources)}
        ${this.related('item.derived', it.derived)}
        ${this.related('item.dependents', it.dependents)}
        ${this.related('item.supports', it.supports)}
        ${this.related('item.backlinks', it.backlinks)}
        ${this.related('item.links_to', it.links_to || [])}
        ${it.related.length ? html`<div class="related"><label>${t('item.related')}</label>
          ${it.related.map((x) => html`<a class="chip link" data-state=${x.state} href=${'i/' + x.id}
            title=${`${x.space_name} · ${Math.round(x.score * 100)}%`}>${x.title}</a>`)}</div>` : nothing}
        ${it.kind !== 'note' && (it.related_state === 'building' || it.related_state === 'offline') ? html`<small>${t('ai.note.' + it.related_state)}</small>` : nothing}
        ${this.editing ? nothing : html`<gtd-note-extras .item=${it}></gtd-note-extras>`}

        <gtd-nudge .item=${it}></gtd-nudge>
        ${this.decisions()}
        ${this.needs()}
        <section class="thread">
          <h2>${t('thread.title')}</h2>
          ${(this.comments || []).filter((c) => !c.in_decision).map((c) => this.comment(c))}
          <form class="inline linking" @submit=${(e) => this.addComment(e)}>
            <textarea rows="1" placeholder=${t('thread.add')} title=${t('thread.add_hint')} @input=${(e) => this.onCommentInput(e.target)}
              @keydown=${(e) => {
                if (e.key === 'Escape' && (this.cpicks || this.apicks)) { e.stopPropagation(); this.cpicks = this.apicks = null; } else if (e.key === 'Tab' && this.apicks) { e.preventDefault(); this.atPick(e.target, this.apicks.list[0]); } else if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); this.apicks = null; e.target.form.requestSubmit(); }
              }}></textarea>
            <button>${t('action.add')}</button>
            <button type="button" title=${t('note.link_hint')} @click=${(e) => {
              const a = e.target.form.querySelector('textarea');
              a.setRangeText('[[', a.selectionStart, a.selectionEnd, 'end');
              a.focus();
              this.onCommentInput(a);
            }}>[[ ${t('note.link')}</button>
            ${this.cpicks ? html`<div class="picker">
              ${this.cpicks.list.length ? this.cpicks.list.map((x) => html`
                <button type="button" @click=${(e) => this.commentPick(e.target.closest('form').querySelector('textarea'), x)}>${x.title} <small>${t('kind.' + x.kind)}</small></button>`)
                : html`<span class="empty">${t('picker.empty')}</span>`}</div>` : nothing}
            ${this.apicks && !this.cpicks ? html`<div class="picker">
              ${this.apicks.list.map((x) => html`
                <button type="button" @click=${(e) => this.atPick(e.target.closest('form').querySelector('textarea'), x)}>@${x.name} <small>${x.hint}</small></button>`)}</div>` : nothing}
          </form>
          ${this.aiWait ? html`<p class="ai-wait"><small>✦ ${t('thread.ai_wait', { model: this.aiWait })}</small></p>` : nothing}
          <label class="check watch" title=${t('watch.hint')}><input type="checkbox" .checked=${watching(it.id)} @change=${(e) => this.setWatch(e.target.checked)}>
            <span>${t('watch.me')}</span></label>
        </section>
        </div>
        <aside class="item-side">
        ${editable ? html`
          <details class="fields" ?open=${this.more ?? (it.kind !== 'note' || window.innerWidth >= 1000)} @toggle=${(e) => { this.more = e.target.open; }}>
            <summary>${t('item.details')}</summary>
            ${this.fields()}
          </details>` : nothing}
        ${it.original ? html`
          <details class="fields"><summary>${t('item.original')}</summary><pre class="original">${it.original}</pre></details>` : nothing}
        </aside>
        </div>
        <footer><small>${t('item.updated', { time: fmtTime(it.updated), user: it.updated_by })} · ${t('item.created_on', { time: fmtTime(it.created) })} · rev ${it.rev}</small></footer>
      </article>`;
  }
}
customElements.define('gtd-note', Note);
