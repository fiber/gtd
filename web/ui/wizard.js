// The generic wizard renderer. A wizard is a step machine on the server
// (wizard/ in Go). Each step says what to ask: this file draws it by step
// type and posts the answer. It knows nothing about any particular wizard.
import { store } from './store.js';
import { t, label, fmtDate } from './i18n.js';
import { View, html, nothing, chips, dateField, timeField, select, go, rests, copyButton } from './widgets.js';
import './prep.js';

class Wizard extends View {
  static properties = {
    kind: {}, item: {}, cancel: {}, skip: { type: Number }, step: { state: true }, values: { state: true }, error: { state: true },
    busy: { state: true }, asking: { state: true },
  };

  connectedCallback() {
    super.connectedCallback();
    // Number keys answer a choice step: 1 for the first option, and so on.
    // With Alt they answer any step, also while typing in one of its fields.
    this._keys = (e) => {
      const typing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName);
      const n = Number((e.code || '').replace(/^Digit/, '')) - 1;
      const o = this.step && !e.metaKey && !e.ctrlKey && (e.altKey || (this.step.type === 'choice' && !typing)) && this.step.options[n];
      if (o) {
        e.preventDefault();
        this.answer(o.value);
      } else if (e.altKey && !e.metaKey && !e.ctrlKey && e.code === 'KeyT' && this.step?.data?.proposed) {
        // Alt+T takes all suggestions, also while typing; Enter then saves.
        e.preventDefault();
        this.take();
      }
    };
    document.addEventListener('keydown', this._keys);
    this.start();
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener('keydown', this._keys);
  }

  async start() {
    const res = await this.run(() => store.wizardStart(this.kind, this.item, this.skip));
    if (!res) return;
    if (res.done) {
      this.step = null;
      this.dispatchEvent(new CustomEvent('finished', { detail: { ...res, empty: true } }));
      return;
    }
    this.session = res.session;
    this.current = res.item;
    this.gen = (this.gen || 0) + 1; // one per item on screen: late answers for an earlier one are dropped
    this.first = res.step.key;
    this.show(res.step);
  }

  // send posts to the wizard session. Sessions live in the server's memory
  // and end when it restarts. A panel knows everything it needs itself (its
  // values), so it starts a new session for the same item and sends again:
  // the user notices nothing.
  async send(body) {
    try {
      return await store.wizardStep(this.kind, this.session, body);
    } catch (e) {
      if (e.message !== 'wizard.expired' || this.step?.type !== 'panel' || !this.current) throw e;
      const res = await store.wizardStart(this.kind, this.current, this.skip);
      if (res.done || res.item !== this.current) throw e;
      this.session = res.session;
      return store.wizardStep(this.kind, this.session, body);
    }
  }

  // show draws a step. With typed (the values before a redraw of the same
  // step), what the user typed meanwhile stays; what the server decides, the
  // choices of live fields and what they bring along, is taken from the step.
  show(step, typed) {
    this.step = step;
    this.error = null;
    this.values = Object.fromEntries((step.fields || []).map((f) => [f.key,
      typed && !f.live && ['text', 'textarea'].includes(f.type) && f.key in typed ? typed[f.key] : f.value || '']));
    this._focus = !typed;
  }

  updated(changed) {
    if (changed.has('step') && this.step && this._focus) this.querySelector('input[type=text], textarea')?.focus();
  }

  set(key, value) {
    this.values = { ...this.values, [key]: value };
    if ((this.step.fields || []).find((f) => f.key === key)?.live) this.redraw();
  }

  // A live field changed: other fields depend on it. The server says what
  // the step looks like with the values so far. One request after the other,
  // and an answer waits for the last one.
  redraw() {
    const gen = this.gen;
    this._redraw = (this._redraw || Promise.resolve()).then(async () => {
      if (gen !== this.gen || !this.step) return;
      try {
        const res = await this.send({ choice: 'change', values: this.values });
        if (gen === this.gen && res.step) this.show(res.step, this.values);
      } catch (e) {
        this.error = { field: e.field, text: t(e.message) };
      }
    });
    return this._redraw;
  }

  // AI, on request (Clarify): the panel stays usable while the model is
  // asked. When it has answered, the panel is drawn again with the proposals
  // at their fields, and with whatever was chosen meanwhile.
  async suggest() {
    if (this.asking) return;
    const gen = this.gen;
    this.asking = true;
    try {
      await this.send({ choice: 'suggest', values: this.values });
      if (gen === this.gen && this.step) await this.redraw();
    } catch (e) {
      if (gen === this.gen) this.error = { field: e.field, text: t(e.message) };
    }
    this.asking = false;
  }

  // take fills the panel with everything the model proposed.
  async take() {
    const gen = this.gen;
    await this._redraw;
    try {
      const res = await this.send({ choice: 'take', values: this.values });
      if (gen === this.gen && res.step) this.show(res.step);
    } catch (e) {
      this.error = { field: e.field, text: t(e.message) };
    }
  }

  async answer(choice) {
    if (this.busy) return;
    this.busy = true;
    await this._redraw;
    try {
      const res = await this.send({ choice, values: this.values });
      if (res.done) {
        this.step = null;
        this.dispatchEvent(new CustomEvent('finished', { detail: res }));
      } else {
        this.show(res.step);
      }
    } catch (e) {
      this.error = { field: e.field, text: t(e.message) };
    }
    this.busy = false;
  }

  field(f) {
    const v = this.values[f.key];
    let input;
    switch (f.type) {
      case 'textarea':
        input = html`<textarea rows="5" .value=${v} @input=${(e) => this.set(f.key, e.target.value)}></textarea>`;
        break;
      case 'date':
        input = dateField(v, (x) => this.set(f.key, x), f.options || []);
        break;
      case 'time':
        input = timeField(v, (x) => this.set(f.key, x));
        break;
      case 'select':
        input = select(f.options, v, (x) => this.set(f.key, x));
        break;
      case 'chips':
        // What is suggested is marked in the row itself (a spark on the chip).
        input = chips(f.options, v, (x) => this.set(f.key, x === v ? '' : x), (f.suggest || []).map((o) => o.value));
        if (f.key === 'context' && f.options.some((o) => o.value.startsWith('agenda:'))) {
          // Places first; the agendas, which grow with the people, on a line of their own.
          const pick = (x) => this.set(f.key, x === v ? '' : x);
          const marked = (f.suggest || []).map((o) => o.value);
          input = html`<div class="chip-rows">${chips(f.options.filter((o) => !o.value.startsWith('agenda:')), v, pick, marked)}
            ${chips(f.options.filter((o) => o.value.startsWith('agenda:')), v, pick, marked)}</div>`;
        }
        break;
      case 'checks': { // a list to tick; the value is the ticked ones, comma-separated
        const on = v ? v.split(',') : [];
        const info = Object.fromEntries((this.step.data?.notes || []).map((n) => [n.id, n]));
        input = html`<div class="checks">${f.options.map((o) => html`
          <label class="check"><input type="checkbox" .checked=${on.includes(o.value)}
            @change=${(e) => this.set(f.key, f.options.map((x) => x.value).filter((x) => (x === o.value ? e.target.checked : on.includes(x))).join(','))}>
            <span class="title">${label(o)}</span>
            ${info[o.value]?.todos ? html`<span class="chip target">${t('sweep.todos', { n: info[o.value].todos })}</span>` : nothing}
            ${info[o.value]?.folder ? html`<span class="chip">${info[o.value].folder}</span>` : nothing}
            <a class="open" href=${'i/' + o.value} target="_blank" rel="noopener">↗</a></label>`)}</div>`;
        break;
      }
      default:
        input = html`<input type="text" .value=${v} list=${f.key === 'waiting_on' ? 'wizard-people' : nothing}
          @input=${(e) => this.set(f.key, e.target.value)}>`;
    }
    return html`
      <div class="field ${this.error?.field === f.key ? 'invalid' : ''}" data-key=${f.key} data-type=${f.type}>
        <label>${t(f.label)}${f.required ? ' *' : ''}</label>
        ${f.suggest?.length && f.type !== 'chips' ? html`<div class="suggest"><span>✦ ${t('wizard.suggested')}</span>
          ${chips(f.type === 'date' ? f.suggest.map((o) => ({ value: o.value, text: fmtDate(o.value) })) : f.suggest, v, (x) => this.set(f.key, x === v ? '' : x))}</div>` : nothing}
        ${input}
        ${f.hint ? html`<small>${t(f.hint)}</small>` : nothing}
        ${this.error?.field === f.key ? html`<small class="error">${this.error.text}</small>` : nothing}
      </div>`;
  }

  // The fields that are not what the step asks: folded away, and the fold
  // says how many of them are set or have a suggestion. Whether it is open
  // is remembered on this device. A field with an error opens it.
  more(s) {
    const list = (s.fields || []).filter((f) => f.more);
    if (!list.length) return nothing;
    const empty = (f) => !this.values[f.key] || (f.key === 'restrict' && this.values[f.key] === (f.options?.[0]?.value ?? ''));
    const set = list.filter((f) => !empty(f)).length;
    const hinted = list.filter((f) => f.suggest?.length && empty(f)).length;
    let open = false;
    try { open = localStorage.getItem('gtd.clarify.more') === '1'; } catch { /* private browsing */ }
    open = open || list.some((f) => f.key === this.error?.field);
    return html`
      <details class="more-fields" ?open=${open} @toggle=${(e) => { try { localStorage.setItem('gtd.clarify.more', e.target.open ? '1' : '0'); } catch { /* private browsing */ } }}>
        <summary>${t('wizard.more')}${set ? html` <span class="chip">${t('wizard.more_set', { n: set })}</span>` : nothing}${hinted ? html` <span class="chip proposal">✦ ${hinted}</span>` : nothing}</summary>
        <div class="fields">${list.map((f) => this.field(f))}</div>
      </details>`;
  }

  // What the step shows besides the question: the original capture, its
  // attachments, what was already done, the plan so far.
  data(d) {
    if (!d) return nothing;
    return html`
      ${d.original ? html`<div class="original-box">${copyButton(d.original, 'original-copy')}<pre class="original">${d.original}</pre></div>` : nothing}
      ${d.similar ? html`<div class="similar"><label>${t('wizard.similar')}</label>
        ${d.similar.map((x) => html`<a class="chip link" data-state=${x.state} href=${'i/' + x.id} target="_blank" rel="noopener">
          ${x.title} · ${Math.round(x.score * 100)}%${x.duplicate ? ' · ' + t('wizard.duplicate') : ''}</a>`)}</div>` : nothing}
      ${(d.attachments || []).map((a) => (a.mime || '').startsWith('image/')
        ? html`<img class="att" src=${'api/v1/att/' + a.sha256} alt=${a.name}>`
        : html`<a class="chip file" href=${'api/v1/att/' + a.sha256} download=${a.name}>${a.name}</a>`)}
      ${d.folders?.length ? html`<p class="facts">${t('sweep.folders')} ${d.folders.map((x) => html`<span class="chip">${x}</span> `)}</p>` : nothing}
      ${d.inbox !== undefined ? html`<p class="facts">${t('review.inbox_count', { inbox: d.inbox, others: d.from_others })}</p>` : nothing}
      ${d.count !== undefined ? html`<p class="facts">${t('review.unsorted_count', { n: d.count })}</p>` : nothing}
      ${d.alive !== undefined ? html`<p class="facts">
        <span class="chip">${d.rollup.done}/${d.rollup.total}</span>
        ${d.rollup.alive ? nothing : rests(d.rollup)}
        ${(d.actions || []).map((x) => html`<span class="chip s-active">${x}</span>`)}</p>` : nothing}
      ${d.since ? html`<p class="facts">${t('review.since', { date: fmtDate(d.since) })}${d.waiting_on ? ' · ' + t('item.waiting_on', { name: d.waiting_on }) : ''}</p>` : nothing}
      ${d.items ? html`<div class="facts">${d.items.map((x) => html`
        <a class="row" href=${'i/' + x.id} target="_blank" rel="noopener"><span class="title">${x.title}</span>
          <span class="meta"><span class="chip ${x.note.startsWith('warning') ? 'slipping' : 'target'}">${t(x.note)}</span>
            ${x.date ? html`<span class="chip">${fmtDate(x.date)}</span>` : nothing}</span></a>`)}</div>` : nothing}
      ${d.areas ? html`<div class="facts">${d.areas.map((x) => html`
        <a class="row" href=${'i/' + x.id} target="_blank" rel="noopener"><span class="title">${x.title}</span>
          <span class="meta"><span class="chip">${t('areas.projects', { n: x.projects })}</span>
            ${x.projects ? nothing : html`<span class="chip stuck">${t('areas.no_projects')}</span>`}</span></a>`)}</div>` : nothing}
      ${d.links ? html`<p class="facts">${d.links.map((l) => html`<a class="button" href=${l.href}>${t(l.label)}</a> `)}</p>` : nothing}
      ${d.done ? html`<ul class="donelist">${d.done.map((x) => html`<li>✓ ${x}</li>`)}</ul>` : nothing}
      ${d.after ? html`<ol class="afterlist">${d.after.map((x) => html`<li>${x}</li>`)}</ol>` : nothing}
      ${d.people ? html`<datalist id="wizard-people">${d.people.map((p) => html`<option value=${p}></option>`)}</datalist>` : nothing}`;
  }

  render() {
    const s = this.step;
    if (!s) return nothing;
    // A panel is a form beside what it is about: the subject's data on one
    // side, the fields and buttons on the other (below it on a narrow screen).
    const panel = s.type === 'panel';
    const form = s.type !== 'choice';
    const d = s.data || {};
    const subject = s.subject ? html`<p class="subject">${d.item
      ? html`<a href=${'i/' + d.item} target="_blank" rel="noopener">${s.subject}</a>` : s.subject}
      ${d.left > 1 ? html`<small> · ${t('review.left', { n: d.left - 1 })}</small>` : nothing}</p>` : nothing;
    const about = { original: d.original, similar: d.similar, attachments: d.attachments };
    return html`
      <form class="wizard step-${s.type}" data-step=${s.key} @submit=${(e) => { e.preventDefault(); this.answer(s.options[0].value); }}>
        <div class="frame-head"><span>${t('wizard.title.' + this.kind)}</span><span>${d.total ? t('wizard.progress', { index: d.index, total: d.total })
          : d.phases ? t('wizard.progress', { index: d.phase, total: d.phases }) : ''}</span></div>
        ${d.phases ? html`<div class="progressbar"><span style=${`width:${Math.round((100 * (d.phase - 1)) / d.phases)}%`}></span></div>` : nothing}
        <div class="frame-body">
        ${panel ? html`<div class="about">${d.original ? nothing : subject}${this.data(about)}</div>` : nothing}
        <div class="answer">
        <h1>${t(s.question)}${panel && d.ai ? html` <button type="button" class="ai" ?disabled=${this.asking}
          title=${t('clarify.suggest_hint', { model: store.me.ai?.name || '' })} @click=${() => this.suggest()}>${this.asking ? t('tasklines.asking') : '✦ ' + t('clarify.suggest')}</button>` : nothing}${panel && d.proposed ? html`
          <button type="button" class="ai take" title=${t('clarify.take_hint')} @click=${() => this.take()}>${t('clarify.take')} <kbd>Alt+T</kbd></button>` : nothing}</h1>
        ${panel ? nothing : subject}
        ${this.data(panel ? { done: d.done, people: d.people } : s.data)}
        <div class="fields">${(s.fields || []).filter((f) => !f.more).map((f) => this.field(f))}</div>
        ${this.more(s)}
        ${panel ? this.data({ after: d.after }) : nothing}
        ${this.error && !s.fields?.some((f) => f.key === this.error.field) ? html`<p class="error">${this.error.text}</p>` : nothing}
        <div class="buttons ${form ? 'form' : 'choice'}">
          ${s.options.map((o, i) => html`
            <button type=${form && i === 0 ? 'submit' : 'button'} ?disabled=${this.busy} data-value=${o.value}
              class=${(s.preselect ? o.value === s.preselect : i === 0) ? 'primary' : ''}
              title=${s.options.length > 1 && i < 9 ? t('wizard.key', { n: i + 1 }) : nothing}
              @click=${form && i === 0 ? null : () => this.answer(o.value)}>${label(o)}</button>`)}
        </div>
        ${this.cancel ? html`<p class="leave">
          ${s.key !== this.first ? html`<button type="button" class="quiet" @click=${() => this.start()}>${t('wizard.restart')}</button>` : nothing}
          <a class="button quiet" href=${this.cancel}>${t('wizard.cancel')}</a></p>` : nothing}
        </div>
        </div>
      </form>`;
  }
}
customElements.define('gtd-wizard', Wizard);

// Clarify: process the inbox, one capture at a time, oldest first (SPEC §5.2).
class Clarify extends View {
  static properties = { item: {}, empty: { state: true } };
  next(e) {
    if (e.detail.empty) {
      this.empty = true;
      return;
    }
    const w = this.querySelector('gtd-wizard');
    w.item = '';
    w.start(); // the next capture
  }
  render() {
    if (this.empty) {
      return html`<section class="done"><h1>${t('clarify.inbox_zero')}</h1>
        <div class="buttons center"><a class="button primary" href="engage">${t('nav.engage')}</a>
          <a class="button" href="done">${t('done.link')}</a>
          <a class="button" href="recent">${t('recent.title')}</a></div></section>`;
    }
    return html`<gtd-wizard kind="clarify" cancel="inbox" .item=${this.item} @finished=${(e) => this.next(e)}></gtd-wizard>`;
  }
}
customElements.define('gtd-clarify', Clarify);

// The unsorted sweep (SPEC §5.7): one cluster of unsorted notes at a time.
// A skipped cluster is passed over for the rest of this visit.
class Sweep extends View {
  static properties = { skip: { state: true }, end: { state: true } };
  constructor() {
    super();
    this.skip = 0;
  }
  next(e) {
    if (e.detail.empty) {
      this.end = e.detail;
      return;
    }
    const w = this.querySelector('gtd-wizard');
    if (!e.detail.ops?.length) this.skip += 1; // skipped: the same clusters come back, so step over it
    w.skip = this.skip;
    w.start();
  }
  render() {
    if (this.end) {
      const building = this.end.state && this.end.state !== 'ok';
      return html`<section class="done"><h1>${t(building ? 'sweep.not_ready' : this.skip ? 'sweep.end' : 'sweep.empty')}</h1>
        ${building ? html`<p>${t('ai.state.' + this.end.state)}</p>` : nothing}
        <a class="button primary" href="notes">${t('nav.notes')}</a></section>`;
    }
    return html`<gtd-wizard kind="sweep" cancel="notes" .skip=${this.skip} @finished=${(e) => this.next(e)}></gtd-wizard>`;
  }
}
customElements.define('gtd-sweep', Sweep);

// The weekly review (SPEC §5.4). Its progress lives on the server, so opening
// this page on another device continues where the last one stopped.
class Review extends View {
  static properties = { summary: { state: true } };
  async finished(e) {
    this.summary = e.detail.summary || {};
    await store.loadMe(); // the banner goes away
    document.querySelector('gtd-app').requestUpdate();
  }
  render() {
    if (this.summary) {
      const n = Object.values(this.summary).reduce((a, b) => a + b, 0);
      return html`<section class="done"><h1>${t('review.done')}</h1>
        <p class="subject">${t('review.decisions', { n })}</p>
        <div class="buttons center"><a class="button primary" href="engage">${t('nav.engage')}</a>
          <a class="button" href="done">${t('done.link')}</a>
          <a class="button" href="recent">${t('recent.title')}</a></div></section>`;
    }
    return html`<p class="review-links"><a class="button" href="done">${t('done.link')}</a>
          <a class="button" href="recent">${t('recent.title')}</a></p>
      <gtd-review-prep></gtd-review-prep>
      <gtd-wizard kind="review" @finished=${(e) => this.finished(e)}></gtd-wizard>
      <p class="leave-review"><button class="quiet" @click=${() => this.stop()}>${t('review.stop')}</button></p>`;
  }
  // Abandon the review: the bar that points back to it goes away. What was
  // decided so far stays decided.
  async stop() {
    await this.run(() => store.stopReview());
    await store.loadMe();
    document.querySelector('gtd-app').requestUpdate();
    go('/engage');
  }
}
customElements.define('gtd-review', Review);

// Process note: turn a note's open task lines into actions.
class Process extends View {
  static properties = { item: {} };
  render() {
    return html`<gtd-wizard kind="note" .item=${this.item} @finished=${() => go('/i/' + this.item)}></gtd-wizard>`;
  }
}
customElements.define('gtd-process', Process);
