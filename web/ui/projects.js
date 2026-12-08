// Projects: the project tree per space, and the plan view of one project
// (SPEC §6.4). Roll-ups, liveness and warnings come from the server.
import { svg } from 'lit';
import { store } from './store.js';
import { t, fmtTime } from './i18n.js';
import { View, html, nothing, row, meta, go, back, toast, select, contextLabel, shown } from './widgets.js';
import { whoChips, whenOf, openMade } from './appoint.js';

// tree orders briefs depth-first by parent and returns [brief, depth] pairs.
function tree(list, rootParent = '') {
  const kids = new Map();
  const ids = new Set(list.map((p) => p.id));
  for (const p of list) {
    const parent = ids.has(p.parent) ? p.parent : rootParent;
    kids.set(parent, [...(kids.get(parent) || []), p]);
  }
  const out = [];
  const walk = (parent, depth) => {
    for (const p of kids.get(parent) || []) {
      out.push([p, depth]);
      walk(p.id, depth + 1);
    }
  };
  walk(rootParent, 0);
  return out;
}

class Projects extends View {
  static keep = ['finished', 'space'];
  static properties = { list: { state: true }, finished: { state: true }, space: { state: true } };

  constructor() {
    super();
    this.space = store.me.user.id;
  }

  async reload() {
    this.list = await this.run(() => store.projects());
  }

  async add(e) {
    e.preventDefault();
    const input = e.target.querySelector('input');
    const title = input.value.trim();
    if (!title) return;
    await this.run(async () => {
      await store.create(this.space, { kind: 'project', title });
      input.value = '';
    });
  }

  // A parked project comes back among the work that is on, with all it holds.
  async activate(p) {
    if (await this.run(async () => { await store.transition(p, 'active'); return true; })) this.reload();
  }

  render() {
    if (!this.list) return nothing;
    const open = (p) => this.finished || !['done', 'dropped'].includes(p.state);
    return html`
      <header class="bar">
        <h1>${t('nav.projects')}</h1>
        <a class="button" href="areas">${t('nav.areas')}</a>
        <label class="check"><input type="checkbox" .checked=${!!this.finished}
          @change=${(e) => { this.finished = e.target.checked; }}> ${t('projects.show_finished')}</label>
      </header>
      <form class="inline" @submit=${(e) => this.add(e)}>
        <input type="text" placeholder=${t('projects.new')}>
        ${store.me.spaces.filter((s) => !s.docs).length > 1 ? select(store.me.spaces.filter((s) => !s.docs).map((s) => ({ id: s.id, title: s.name })), this.space, (v) => { this.space = v; }) : nothing}
        <button>${t('action.add')}</button>
      </form>
      ${store.me.spaces.map((sp) => {
        const mine = this.list.filter((p) => p.space === sp.id && open(p) && !p.parked);
        if (!mine.length) return nothing;
        return html`
          ${store.me.spaces.length > 1 ? html`<h2>${sp.name}</h2>` : nothing}
          ${tree(mine).map(([p, depth]) => html`
            <div class="indent" style=${`--depth:${depth}`}>${row(p, { href: '/p/' + p.id, state: p.state !== 'active', area: true })}</div>`)}`;
      })}
      ${this.list.some((p) => p.parked && open(p)) ? html`
        <h2 class="parked-head">${t('projects.parked')} <span class="count">${this.list.filter((p) => p.parked && p.state === 'someday').length}</span></h2>
        <p class="hint">${t('projects.parked_hint')}</p>
        ${store.me.spaces.map((sp) => {
          const lot = this.list.filter((p) => p.space === sp.id && open(p) && p.parked);
          if (!lot.length) return nothing;
          return html`${tree(lot).map(([p, depth]) => html`
            <div class="indent" style=${`--depth:${depth}`}>${row(p, { href: '/p/' + p.id, area: true,
              actions: p.state === 'someday' ? html`<button @click=${(e) => { e.preventDefault(); e.stopPropagation(); this.activate(p); }}>${t('transition.active')}</button>` : nothing })}</div>`)}`;
        })}` : nothing}
      ${this.list.length ? nothing : html`<p class="empty">${t('projects.empty')}</p>`}`;
  }
}
customElements.define('gtd-projects', Projects);

// lanes lays out the dependencies among the actions of one project, as they
// are listed: every action that others wait for gets a vertical line beside
// the list, from itself to the last of them. Lines that do not overlap
// share a lane. Which action waits for which is the server's (waits_for).
function lanes(rows) {
  const at = new Map(rows.map((a, i) => [a.id, i]));
  const by = new Map();
  rows.forEach((a, i) => (a.waits_for || []).forEach((w) => {
    if (!at.has(w.id)) return;
    const src = at.get(w.id);
    const l = by.get(w.id) || { id: w.id, title: w.title, src, min: src, max: src, targets: new Set() };
    l.min = Math.min(l.min, i);
    l.max = Math.max(l.max, i);
    l.targets.add(a.id);
    by.set(w.id, l);
  }));
  const list = [...by.values()].sort((a, b) => a.min - b.min || a.src - b.src);
  const ends = [];
  for (const l of list) {
    let k = ends.findIndex((end) => end < l.min);
    if (k < 0) k = ends.length;
    ends[k] = l.max;
    l.lane = k;
  }
  return { at, list, width: ends.length ? ends.length * LANE + 10 : 0 };
}
const LANE = 9;
const OUT = '64%', IN = '36%'; // where a line leaves its action, and where one arrives

// gutter draws what of those lines passes row i: a line leaves the action
// others wait for, runs down, and ends with an arrow at each that waits.
// Without an action (a heading between two rows) the lines only pass.
function gutter(g, i, a, hot) {
  const W = g.width;
  return svg`<svg class="deps" width=${W} height="100%" aria-hidden="true">${g.list.map((l) => {
    const pass = a ? l.min <= i && i <= l.max : l.min < i && i <= l.max;
    if (!pass) return nothing;
    const x = W - 6 - l.lane * LANE;
    const src = a && l.src === i, tgt = a && l.targets.has(a.id);
    const y = src ? OUT : tgt ? IN : null;
    const top = !a || i > l.min ? '0' : y, bottom = !a || i < l.max ? '100%' : y;
    return svg`<g class=${hot && (l.id === hot || l.targets.has(hot)) ? 'hot' : ''}>
      <line x1=${x} y1=${top} x2=${x} y2=${bottom}/>
      ${src ? svg`<line x1=${x} y1=${OUT} x2=${W} y2=${OUT}/>` : nothing}
      ${tgt ? svg`<line x1=${x} y1=${IN} x2=${W - 4} y2=${IN}/>
        <svg x=${W - 6} y=${IN} overflow="visible"><path d="M0 -3.5 L6 0 L0 3.5 Z"/><title>${t('item.waits_for', { title: l.title })}</title></svg>` : nothing}
    </g>`;
  })}</svg>`;
}

class Plan extends View {
  static keep = ['closed'];
  static properties = { project: {}, plan: { state: true }, comments: { state: true }, closed: { state: true }, over: { state: true }, steps: { state: true }, asking: { state: true }, hot: { state: true } };

  constructor() {
    super();
    this.closed = [];
  }

  willUpdate(changed) {
    if (changed.has('project') && changed.get('project') !== undefined) this.reload();
  }

  async reload() {
    this.plan = await this.run(() => store.plan(this.project));
    this.comments = (await this.run(() => store.comments(this.project))) || [];
  }

  get root() { return this.plan.projects[0]; }

  title(id) {
    const all = [...this.plan.projects, ...this.plan.actions];
    return all.find((x) => x.id === id)?.title || '';
  }

  async addAction(e, project) {
    e.preventDefault();
    const input = e.target.querySelector('input');
    const title = input.value.trim();
    if (!title) return;
    await this.run(async () => {
      await store.create(this.plan.space, { kind: 'action', title, project: project.id, area: project.area || '' });
      input.value = '';
    });
  }

  // AI, on request: the next steps of this project. What comes back is a
  // list to tick and reword; nothing is added until "Add".
  async propose() {
    this.asking = true;
    const res = await this.run(() => store.proposeSteps(this.root.id));
    this.asking = false;
    if (!res) return;
    this.steps = res.steps.length ? res.steps.map((s) => ({ ...s, on: true })) : null;
    if (!res.steps.length) toast(t('steps.none'));
  }

  async addSteps() {
    const list = this.steps.filter((s) => s.on && s.title.trim()).map(({ on, ...s }) => ({ ...s, title: s.title.trim() }));
    if (!list.length) return;
    const res = await this.run(() => store.addSteps(this.root.id, list));
    if (!res) return;
    this.steps = null;
    toast(t(res.added === 1 ? 'steps.added_one' : 'steps.added', { n: res.added }));
  }

  proposals() {
    const n = this.steps.filter((s) => s.on && s.title.trim()).length;
    return html`
      <form class="notice proposals steps" @submit=${(e) => { e.preventDefault(); this.addSteps(); }}>
        <label>✦ ${t('steps.title')}</label>
        <small>${t('steps.about')}</small>
        ${this.steps.map((s, i) => html`
          <div class="step"><span class="n">${i + 1}</span>
            <input type="checkbox" .checked=${s.on} aria-label=${t('steps.take')} @change=${(e) => { s.on = e.target.checked; this.requestUpdate(); }}>
            <input type="text" maxlength="200" .value=${s.title} @input=${(e) => { s.title = e.target.value; this.requestUpdate(); }}>
            <span class="meta">
              ${s.context ? html`<span class="chip context">${contextLabel(s.context)}</span>` : nothing}
              ${s.time ? html`<span class="chip">${t('time.' + s.time)}</span>` : nothing}
              ${s.energy ? html`<span class="chip">${t('energy.' + s.energy)}</span>` : nothing}</span></div>`)}
        <div class="buttons"><button class="primary" type="submit" ?disabled=${!n}>${t(n === 1 ? 'steps.add_one' : 'steps.add', { n })}</button>
          <button type="button" @click=${() => { this.steps = null; }}>${t('action.cancel')}</button></div>
      </form>`;
  }

  // Thread quick-add: a line into the project's thread, e.g. "call the
  // plumber about the quote", and one tap to turn a thread entry into an action.
  async addComment(e) {
    e.preventDefault();
    const input = e.target.querySelector('input');
    if (!input.value.trim()) return;
    await this.run(async () => {
      await store.comment(this.root, input.value.trim());
      input.value = '';
    });
  }

  async makeAction(c) {
    const title = c.body.split('\n')[0].slice(0, 200);
    await this.run(async () => {
      await store.create(this.plan.space, { kind: 'action', title, project: this.root.id, area: this.root.area || '' });
      toast(t('thread.action_created'));
    });
  }

  // A shared action leaves this project's plan; the action itself and its
  // home project are untouched.
  async unshare(a, p) {
    await this.run(async () => {
      const it = await store.item(a.id);
      await store.patch(it, { also_for: (it.also_for || []).filter((id) => id !== p.id) });
    });
  }

  // One tap files a suggested note into this project.
  async fileHere(n) {
    const ops = [{ type: 'patch', item: n.id, base_rev: n.rev, changes: [{ field: 'project', new: this.root.id }] }];
    if (n.state === 'unsorted') {
      ops.push({ type: 'transition', item: n.id, base_rev: n.rev + 1, changes: [{ field: 'state', new: 'filed' }] });
    }
    await this.run(() => store.ops(this.plan.space, ops));
  }

  async newNote() {
    const res = await this.run(() => store.create(this.plan.space, {
      kind: 'note', state: 'filed', project: this.root.id, title: t('note.new_title', { date: fmtTime(new Date().toISOString()) }),
    }));
    if (res) go('/i/' + res.ops[0].item + '?edit=1');
  }

  // Drag and drop: an action dropped on an action waits for it; a project
  // dropped on a project becomes its child. The server checks both.
  drag(e, kind, id) {
    e.dataTransfer.setData('text/plain', kind + ':' + id);
    e.dataTransfer.effectAllowed = 'link';
  }

  async drop(e, kind, target) {
    e.preventDefault();
    this.over = null;
    const [k, id] = (e.dataTransfer.getData('text/plain') || '').split(':');
    if (k !== kind || !id || id === target.id) return;
    await this.run(async () => {
      const dragged = await store.item(id);
      if (kind === 'action') {
        await store.patch(dragged, { blocked_by: [...new Set([...(dragged.blocked_by || []), target.id])] });
        toast(t('plan.now_waits', { a: dragged.title, b: target.title }));
      } else {
        await store.patch(dragged, { parent: target.id });
      }
    });
  }

  dropTarget(kind, b) {
    return {
      over: (e) => { e.preventDefault(); this.over = b.id; },
      leave: () => { if (this.over === b.id) this.over = null; },
      drop: (e) => this.drop(e, kind, b),
    };
  }

  node(p, depth) {
    const actions = this.plan.actions.filter((a) => a.project === p.id);
    const areas = [...new Set(actions.map((a) => a.area_title || ''))].sort();
    // The dependencies among them, drawn beside the list as it is shown.
    const g = lanes(areas.flatMap((area) => actions.filter((a) => (a.area_title || '') === area)));
    const closed = this.closed.includes(p.id);
    const dt = this.dropTarget('project', p);
    return html`
      <section class="plan-node indent ${this.over === p.id ? 'over' : ''} ${g.width ? 'deps' : ''}" style=${`--depth:${depth};--gutter:${g.width}px`}
        @dragover=${dt.over} @dragleave=${dt.leave} @drop=${dt.drop}>
        <div class="plan-head" draggable="true" @dragstart=${(e) => this.drag(e, 'project', p.id)}>
          <button class="toggle" aria-expanded=${!closed}
            @click=${() => { this.closed = closed ? this.closed.filter((x) => x !== p.id) : [...this.closed, p.id]; }}>${closed ? '▸' : '▾'}</button>
          <a class="title" href=${'i/' + p.id}>${shown(p)}</a>
          <span class="meta">${meta(p, { state: p.state !== 'active', area: true })}</span>
        </div>
        ${closed ? nothing : html`
          ${areas.map((area) => html`
            ${area ? html`<h3 class="plan-area">${g.width ? gutter(g, g.at.get(actions.find((a) => (a.area_title || '') === area).id), null, this.hot) : nothing}${area}</h3>` : nothing}
            ${actions.filter((a) => (a.area_title || '') === area).map((a) => {
              const at = this.dropTarget('action', a);
              // What it waits for in this list is drawn; the rest stays a chip.
              const drawn = g.width ? { ...a, waits_for: (a.waits_for || []).filter((w) => !g.at.has(w.id)) } : a;
              return html`
                <div class="plan-action ${this.over === a.id ? 'over' : ''} ${['done', 'dropped'].includes(a.state) ? 'finished' : ''}"
                  draggable="true" @dragstart=${(e) => { e.stopPropagation(); this.drag(e, 'action', a.id); }}
                  @dragover=${(e) => { e.stopPropagation(); at.over(e); }} @dragleave=${at.leave}
                  @drop=${(e) => { e.stopPropagation(); at.drop(e); }}
                  @mouseenter=${() => { if (g.width) this.hot = a.id; }} @mouseleave=${() => { if (this.hot === a.id) this.hot = null; }}
                  @focusin=${() => { if (g.width) this.hot = a.id; }} @focusout=${() => { if (this.hot === a.id) this.hot = null; }}>
                  ${g.width ? gutter(g, g.at.get(a.id), a, this.hot) : nothing}
                  ${row(drawn, { state: true, noProject: true })}
                </div>`;
            })}`)}
          ${(this.plan.shared || []).filter((a) => a.in === p.id).map((a) => html`
            <div class="plan-action shared ${['done', 'dropped'].includes(a.state) ? 'finished' : ''}">
              ${row(a, { state: true, noProject: true, noAlso: true, actions: html`
                <span class="chip project from" title=${t('plan.shared_hint')}>${t('plan.shared_from', { title: a.project_title })}</span>
                <button title=${t('plan.unshare_hint')} @click=${() => this.unshare(a, p)}>${t('plan.unshare')}</button>` })}
            </div>`)}
          ${store.pending.adds.filter((a) => a.project === p.id).map((a) => html`
            <div class="plan-action unsent"><div class="row"><span class="mark" data-kind="action" data-state="next"></span>
              <span class="row-main"><span class="title">${a.title}</span>
                <span class="meta"><span class="chip unsent">${t('offline.add_unsent')}</span></span></span></div></div>`)}
          <form class="inline" @submit=${(e) => this.addAction(e, p)}>
            <input type="text" placeholder=${t('plan.add_action')}><button>${t('action.add')}</button>
          </form>`}
      </section>`;
  }

  render() {
    const pl = this.plan;
    if (!pl) return nothing;
    return html`
      <header class="bar">
        <button class="back" @click=${() => back('/projects')}>‹ ${t('action.back')}</button>
        <span class="buttons">
          ${store.me.ai?.on && !['done', 'dropped', 'trashed'].includes(this.root.state) ? html`<button ?disabled=${this.asking}
            title=${t('steps.hint', { model: store.me.ai.name })} @click=${() => this.propose()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('steps.propose')}</button>` : nothing}
          <a class="button" href=${'i/' + this.root.id}>${t('plan.details')}</a></span>
      </header>
      ${this.steps ? this.proposals() : nothing}
      ${pl.warnings.length ? html`<ul class="warnings">${pl.warnings.map((w) => html`
        <li>${t('warning.' + w.Type, { item: this.title(w.Item), other: this.title(w.Other) })}</li>`)}</ul>` : nothing}
      ${tree(pl.projects).map(([p, depth]) => this.node(p, depth))}

      ${(pl.built_on || []).length ? html`
        <h2 title=${t('plan.built_on_hint')}>${t('plan.built_on')}</h2>
        ${pl.built_on.map((f) => html`
          <section class="plan-node foundation">
            <div class="plan-head"><a class="title" href=${'p/' + f.id}>${shown(f)}</a>
              <span class="meta">${meta(f, { state: f.state !== 'active' })}</span></div>
            ${f.next.map((a) => html`<div class="plan-action">${row(a, { state: a.state !== 'next', noProject: true })}</div>`)}
            ${f.more ? html`<p class="hint"><a href=${'p/' + f.id}>${t('plan.built_on_more', { n: f.more })}</a></p>` : nothing}
            ${!f.next.length ? html`<p class="hint">${t('plan.built_on_none')}</p>` : nothing}
          </section>`)}` : nothing}
      ${(pl.supports || []).length ? html`
        <h2 title=${t('plan.supports_hint')}>${t('plan.supports')}</h2>
        ${pl.supports.map((s) => row(s, { href: '/p/' + s.id, state: s.state !== 'active' }))}` : nothing}

      ${pl.suggested.length ? html`
        <h2>${t('plan.belong_here')}</h2>
        ${pl.suggested.map((n) => row(n, { actions: html`<button @click=${() => this.fileHere(n)}>${t('plan.file_here')}</button>` }))}` : nothing}
      ${(pl.appointments || []).length ? html`
        <h2>${t('plan.appointments')}</h2>
        ${pl.appointments.map((e) => html`<div class="row appointment"><span class="row-main"><span class="title">${e.title || t('day.untitled')}</span>
          <span class="meta"><span class="ages">${whenOf(e)}</span>${whoChips({ ...e, project: '' })}
            ${e.join ? html`<a class="chip link join" href=${e.join} target="_blank" rel="noopener">${t('day.join')}</a>` : nothing}</span></span>
          <span class="row-actions"><button @click=${() => openMade(this, e, false)}>${t(e.prep ? 'appoint.prep_open' : 'appoint.prep')}</button>
            <button @click=${() => openMade(this, e, true)}>${t(e.notes ? 'appoint.notes_open' : 'appoint.notes')}</button></span></div>`)}` : nothing}
      <h2>${t('plan.notes')}</h2>
      ${pl.notes.map((n) => row(n, { noProject: true }))}
      ${(pl.shared_notes || []).map((n) => html`
        <div class="plan-action shared">
          ${row(n, { noProject: true, noAlso: true, actions: html`
            <span class="chip project from" title=${t('plan.shared_note_hint')}>${t('plan.shared_from', { title: n.project_title })}</span>
            <button title=${t('plan.unshare_hint')} @click=${() => this.unshare(n, { id: n.in })}>${t('plan.unshare')}</button>` })}
        </div>`)}
      <button @click=${() => this.newNote()}>${t('note.new')}</button>

      <h2>${t('thread.title')}</h2>
      <form class="inline" @submit=${(e) => this.addComment(e)}>
        <input type="text" placeholder=${t('thread.quick_add')}><button>${t('action.add')}</button>
      </form>
      ${[...(this.comments || [])].reverse().filter((c) => !c.deleted).slice(0, 8).map((c) => html`
        <div class="comment">
          <div class="comment-head"><b>${c.author_name}</b> <span>${fmtTime(c.ts)}</span>
            <button class="link" @click=${() => this.makeAction(c)}>${t('thread.make_action')}</button></div>
          <div class="body" .innerHTML=${c.body_html}></div>
        </div>`)}`;
  }
}
customElements.define('gtd-plan', Plan);
