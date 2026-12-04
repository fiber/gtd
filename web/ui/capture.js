// Capture: one text field, camera, file. Enter submits and the field is empty
// again, with a brief confirmation and nothing else (D-02).
import { store } from './store.js';
import { t } from './i18n.js';
import { View, html, nothing, icon, stateChip, toast, go, chips, privacy, pastedFiles, fileChips, logo } from './widgets.js';

class Capture extends View {
  static properties = { voice: { state: true }, files: { state: true }, split: { state: true }, done: { state: true }, busy: { state: true }, similar: { state: true }, private: { state: true }, to: { state: true }, detail: { state: true }, picking: { state: true } };

  constructor() {
    super();
    this.files = [];
    this.to = ''; // here, in the personal inbox
    // Title and text in two fields, for a capture that is written out: the
    // choice is this device's.
    this.detail = false;
    try { this.detail = localStorage.getItem('gtd.capture.detail') === '1'; } catch { /* private browsing */ }
    // Privacy mode (the switch is in the title bar): nothing from the past
    // appears on this screen.
    this.private = privacy.on;
    this._privacy = (e) => {
      this.private = e.detail;
      clearTimeout(this._lookup);
      this.similar = null;
      if (!this.private) this.lookup();
    };
  }

  connectedCallback() {
    super.connectedCallback();
    window.addEventListener('gtd-privacy', this._privacy);
  }
  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener('gtd-privacy', this._privacy);
    if (this.voice) this.stopVoice(false);
  }

  // Voice: speak a thought instead of typing it. The recording is always
  // kept and attached, so that what was said is never lost. Where the
  // browser can turn speech into text (its own speech service does that, on
  // the device or at the browser's maker), the words appear in the field as
  // they are understood. Stop captures both; the cross throws both away.
  get canRecord() { return !!((navigator.mediaDevices?.getUserMedia && window.MediaRecorder) || window.SpeechRecognition || window.webkitSpeechRecognition); }

  // Some phones give the microphone to one listener only: while gtd
  // records, the speech service hears nothing. A device where that showed
  // (sound came in, no word came back) is remembered in this browser and
  // from then on only listens: the words are the capture, without a
  // recording.
  get wordsOnly() {
    try { return localStorage.getItem('gtd-voice-words') === '1'; } catch { return false; }
  }

  setWordsOnly(on) {
    try { if (on) localStorage.setItem('gtd-voice-words', '1'); else localStorage.removeItem('gtd-voice-words'); } catch { /* it holds for this recording */ }
  }

  // toWords gives the microphone up in the middle of a recording, so that
  // the speech service gets it.
  toWords(v) {
    v.words = true;
    this.setWordsOnly(true);
    this.release(v);
    try { v.sr?.abort(); } catch { /* it listens again when it ends */ }
    this.requestUpdate();
  }

  release(v) {
    clearInterval(v.meter);
    if (v.rec) v.rec.ondataavailable = null;
    try { v.rec?.stop(); } catch { /* it had not started */ }
    for (const track of v.stream?.getTracks() || []) track.stop();
    try { v.audio?.close(); } catch { /* closed */ }
    v.rec = v.stream = v.audio = null;
    v.chunks = [];
  }

  // recordToo goes back to recording, for a device that was taken for one
  // of those phones by mistake.
  async recordToo() {
    this.setWordsOnly(false);
    await this.stopVoice(false);
    this.startVoice();
  }

  // The language the speech service listens in: gtd's own, unless this
  // device was told otherwise on the recording line (kept in this browser).
  get speechLang() {
    let own = '';
    try { own = localStorage.getItem('gtd-speech-lang') || ''; } catch { /* no storage: gtd's language */ }
    return ['de', 'en'].includes(own) ? own : store.me?.lang || 'en';
  }

  // otherLang switches it while recording: what was understood so far
  // stays, and the service listens again in the other language.
  otherLang() {
    const to = this.speechLang === 'de' ? 'en' : 'de';
    try { localStorage.setItem('gtd-speech-lang', to); } catch { /* it holds for this recording only */ }
    try { this.voice?.sr?.stop(); } catch { /* it had stopped: the next round uses it */ }
    this.requestUpdate();
  }

  async startVoice() {
    if (this.voice || this.busy) return;
    const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
    const canTape = !!(navigator.mediaDevices?.getUserMedia && window.MediaRecorder);
    const v = { stream: null, rec: null, chunks: [], before: this.field.value.trim(), said: '', seconds: 0, sr: null, heard: false, words: !!SR && (this.wordsOnly || !canTape), loud: 0 };
    if (!v.words) {
      try { v.stream = await navigator.mediaDevices.getUserMedia({ audio: true }); } catch { toast(t('capture.voice_denied')); return; }
      v.rec = new MediaRecorder(v.stream);
      v.rec.ondataavailable = (e) => { if (e.data.size) v.chunks.push(e.data); };
      v.rec.start();
      if (SR) {
        // Is there sound while no word comes back? Two seconds of it, and
        // the microphone goes to the speech service alone.
        try {
          v.audio = new AudioContext();
          v.audio.resume?.().catch(() => {});
          const an = v.audio.createAnalyser();
          v.audio.createMediaStreamSource(v.stream).connect(an);
          const buf = new Uint8Array(an.fftSize);
          v.meter = setInterval(() => {
            if (v.heard || this.voice !== v) { clearInterval(v.meter); return; }
            // A browser that will not let the meter run gets twice the
            // time instead: four seconds without a word.
            if (v.audio.state !== 'running') v.loud += 50;
            else {
              an.getByteTimeDomainData(buf);
              let sum = 0;
              for (const x of buf) sum += (x - 128) ** 2;
              if (Math.sqrt(sum / buf.length) / 128 > 0.05) v.loud += 100;
            }
            if (v.loud >= 2000) this.toWords(v);
          }, 100);
        } catch { /* no meter: it records, with or without words */ }
      }
    }
    if (SR) {
      const listen = () => {
        const sr = new SR();
        const lang = this.speechLang;
        sr.lang = (navigator.language || '').toLowerCase().startsWith(lang) ? navigator.language : { de: 'de-DE', en: 'en-US' }[lang] || lang;
        sr.continuous = true;
        sr.interimResults = true;
        sr.onresult = (e) => {
          let fin = '';
          let now = '';
          for (const r of e.results) if (r.isFinal) fin += r[0].transcript; else now += r[0].transcript;
          v.round = fin;
          v.heard = true;
          this.field.value = [v.before, (v.said + ' ' + fin + ' ' + now).replace(/\s+/g, ' ').trim()].filter(Boolean).join(v.before ? '\n' : '');
          this.grow();
        };
        // The service stops listening after a pause: what it understood
        // is kept, and it listens again while the recording runs.
        sr.onend = () => {
          v.said = (v.said + ' ' + (v.round || '')).trim();
          v.round = '';
          if (this.voice === v && !v.failed) { try { listen(); } catch { /* the recording goes on without words */ } } else v.ended?.();
        };
        // A pause is no failure. Anything else is said, with the browser's
        // own word for it, and it does not try again: the recording runs on.
        sr.onerror = (e) => {
          if (e.error === 'no-speech' || e.error === 'aborted') return;
          v.failed = e.error || 'error';
          this.requestUpdate();
        };
        v.sr = sr;
        sr.start();
      };
      try { listen(); } catch { v.sr = null; }
    }
    v.timer = setInterval(() => { v.seconds++; this.requestUpdate(); }, 1000);
    this.voice = v;
  }

  // stopVoice ends the recording. With keep it is attached and captured,
  // together with the words that were understood.
  async stopVoice(keep) {
    const v = this.voice;
    if (!v) return;
    this.voice = null;
    clearInterval(v.timer);
    clearInterval(v.meter);
    const recorded = v.rec ? new Promise((done) => { v.rec.onstop = done; setTimeout(done, 2000); }) : null;
    try { v.rec?.stop(); } catch { /* it had not started */ }
    if (v.sr) {
      // The last words arrive a moment after the stop.
      const last = new Promise((done) => { v.ended = done; setTimeout(done, 1500); });
      try { v.sr.stop(); } catch { v.ended(); }
      await last;
    }
    await recorded;
    const chunks = v.chunks;
    const mime = v.rec?.mimeType;
    this.release(v);
    if (!keep) {
      this.field.value = v.before;
      this.grow();
      return;
    }
    if (!chunks.length && !this.field.value.trim() && !this.files.length) { toast(t('capture.voice_nothing')); return; }
    const type = (mime || chunks[0]?.type || 'audio/webm').split(';')[0];
    const ext = type.includes('mp4') ? 'm4a' : type.includes('ogg') ? 'ogg' : 'webm';
    const d = new Date();
    const two = (n) => String(n).padStart(2, '0');
    const stamp = `${d.getFullYear()}${two(d.getMonth() + 1)}${two(d.getDate())}-${two(d.getHours())}${two(d.getMinutes())}${two(d.getSeconds())}`;
    if (chunks.length) this.files = [...this.files, new File(chunks, `voice-${stamp}.${ext}`, { type })];
    await this.submit();
  }

  firstUpdated() { this.first.focus(); }

  // With title and text apart, the capture is the title, an empty line and
  // the text: what the server reads as title and notes of any capture.
  get heading() { return this.querySelector('.capture-title'); }
  get first() { return this.heading || this.field; }
  get text() {
    if (!this.detail) return this.field.value.trim();
    return [this.heading.value.trim(), this.field.value.trim()].filter(Boolean).join('\n\n');
  }
  clear() {
    this.field.value = '';
    if (this.heading) this.heading.value = '';
  }
  async setDetail(on) {
    const text = this.text;
    this.detail = on;
    this.split = null;
    try { localStorage.setItem('gtd.capture.detail', on ? '1' : '0'); } catch { /* private browsing */ }
    await this.updateComplete;
    // What was typed stays: its first line is the title.
    const [head, ...rest] = text.split('\n');
    if (on) { this.heading.value = head; this.field.value = rest.join('\n').trim(); } else this.field.value = text;
    this.grow();
    this.first.focus();
  }
  onTitleKey(e) {
    if (e.key !== 'Enter') return;
    e.preventDefault();
    if (e.metaKey || e.ctrlKey) this.submit(); else this.field.focus();
  }

  // Where a capture can go besides the personal inbox here: a shared space
  // (Clarify then proposes it) or the inbox on a linked server. Values are
  // "space:<id>" and "link:<name>"; '' is here.
  get places() {
    const me = store.me;
    const out = [{ value: '', label: 'capture.here' }];
    if (!me) return out; // the session just ended: the login page is about to take over
    for (const sp of me.spaces) if (sp.id !== me.user.id) out.push({ value: 'space:' + sp.id, text: sp.name });
    for (const name of me.links || []) out.push({ value: 'link:' + name, text: '→ ' + name });
    return out;
  }
  // The other people with an account here: a capture can go straight into
  // one's inbox ("user:<id>").
  get people() {
    return Object.entries(store.me?.names || {}).map(([id, name]) => ({ id, name })).filter((p) => (store.me.users || []).includes(p.name)).sort((a, b) => a.name.localeCompare(b.name));
  }
  // The chips above the field: the places, then the people. Up to five
  // people are chips themselves; more are behind one chip that opens them.
  get destinations() {
    const people = this.people.map((p) => ({ value: 'user:' + p.id, text: '→ ' + p.name }));
    if (people.length <= 5) return [...this.places, ...people];
    // The ones captured for lately keep their chip (the server remembers
    // four), and so does whoever is chosen now.
    const recent = (store.me?.recent || []).map((id) => 'user:' + id);
    const shown = [...recent.map((v) => people.find((p) => p.value === v)).filter(Boolean), ...people.filter((p) => p.value === this.to && !recent.includes(p.value))];
    return [...this.places, ...shown, { value: 'pick', label: 'capture.to_person' }];
  }
  get dest() {
    const [kind, ...rest] = this.to.split(':');
    return this.to ? { [kind]: rest.join(':') } : {};
  }
  get field() { return this.querySelector('textarea'); }

  onKey(e) {
    if (this.detail) { // Enter is a new line in the text; Ctrl+Enter captures
      if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); this.submit(); }
      return;
    }
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { // capture and decide right away
      e.preventDefault();
      this.submit(false, true);
    } else if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      this.submit();
    }
  }

  // A paste of several lines asks once: one item or one per line?
  // A pasted image (a screenshot from the clipboard) or file is attached.
  onPaste(e) {
    const files = pastedFiles(e.clipboardData);
    if (files.length) {
      e.preventDefault();
      this.files = [...this.files, ...files];
      return;
    }
    const text = e.clipboardData?.getData('text') || '';
    const lines = text.split('\n').map((l) => l.trim()).filter(Boolean);
    if (lines.length > 1 && !this.detail && !this.field.value.trim()) {
      e.preventDefault();
      this.field.value = text.trim();
      this.split = lines;
      this.grow();
    }
  }

  // While typing, look for what is already there: the same thought from last
  // week is better continued than captured twice. It never gets in the way:
  // Enter captures, whatever is shown.
  lookup() {
    clearTimeout(this._lookup);
    const text = (this.detail ? this.heading.value : this.field.value).trim();
    if (this.private || text.length < 8 || text.includes('\n')) {
      this.similar = null;
      return;
    }
    this._lookup = setTimeout(async () => {
      try {
        const res = await store.search(text);
        if (this.private || (this.detail ? this.heading?.value : this.field.value).trim() !== text) return; // switched off or typed on meanwhile
        this.similar = res.hits.filter((h) => h.state !== 'trashed').slice(0, 4);
      } catch { /* suggestions are optional */ }
    }, 350);
  }

  // Add what was typed to an existing item's thread instead of capturing it.
  async addTo(hit) {
    const text = this.text;
    if (!text) return;
    await this.run(async () => {
      await store.comment(hit, text);
      this.clear();
      this.similar = null;
      this.grow();
      toast(t('capture.added', { title: hit.title }));
    });
    this.field.focus();
  }

  grow() {
    const f = this.field;
    f.style.height = 'auto';
    f.style.height = f.scrollHeight + 'px';
  }

  onDrop(e) {
    const files = pastedFiles(e.dataTransfer);
    if (!files.length) return;
    e.preventDefault();
    this.files = [...this.files, ...files];
  }

  addFiles(e) {
    this.files = [...this.files, ...e.target.files];
    e.target.value = '';
  }

  // submit captures what is in the box. With clarify it is captured as one
  // item and Clarify opens on it at once, ahead of the rest of the inbox.
  async submit(asLines, clarify) {
    const text = this.text;
    if ((!text && !this.files.length) || this.busy) return;
    if (this.split && asLines === undefined) return; // answer the question first
    this.busy = true;
    let made = null;
    const to = this.dest;
    await this.run(async () => {
      if (asLines) {
        for (const line of this.split) made = await store.capture(line, null, to);
      } else {
        made = await store.capture(text, this.files, to);
      }
      this.waits = !!made?.queued; // no connection: it is kept here and sent later
      // The next thought is private again unless it is sent elsewhere on purpose.
      this.to = '';
      this.sent = to.link || made?.sent || '';
      if (to.user && store.me) store.me.recent = [to.user, ...(store.me.recent || []).filter((id) => id !== to.user)].slice(0, 4);
      this.clear();
      this.files = [];
      this.split = null;
      this.similar = null;
      clearTimeout(this._lookup);
      this.grow();
      this.done = true;
      clearTimeout(this._done);
      this._done = setTimeout(() => { this.done = false; }, 1500);
    });
    this.busy = false;
    if (clarify && made?.id && !made.sent) {
      go('/clarify?item=' + encodeURIComponent(made.id));
      return;
    }
    this.first.focus();
  }

  render() {
    return html`
      <p class="capture-brand">${logo(34)}gtd</p>
      ${this.places.length > 1 || this.people.length ? html`
        <div class="capture-to" title=${t('capture.to_hint')}>
          ${chips(this.destinations, [this.to], (v) => {
            if (v === 'pick') { this.picking = !this.picking; return; }
            this.to = v; this.picking = false; this.first.focus();
          })}
          ${this.picking ? html`<div class="capture-people">
            ${chips(this.people.map((p) => ({ value: 'user:' + p.id, text: '→ ' + p.name })), [this.to], (v) => { this.to = v; this.picking = false; this.first.focus(); })}
          </div>` : nothing}
        </div>` : nothing}
      <section class="capture ${this.detail ? 'detail' : ''}">
        ${this.detail ? html`<input class="capture-title" type="text" maxlength="200" placeholder=${t('capture.title')} aria-label=${t('capture.title')}
          @keydown=${(e) => this.onTitleKey(e)} @input=${() => this.lookup()}>` : nothing}
        <textarea rows=${this.detail ? 5 : 1} placeholder=${this.detail ? t('capture.body') : t('capture.placeholder')} aria-label=${this.detail ? t('capture.body') : t('nav.capture')}
          @keydown=${(e) => this.onKey(e)} @paste=${(e) => this.onPaste(e)} @drop=${(e) => this.onDrop(e)} @dragover=${(e) => { if (e.dataTransfer?.types?.includes('Files')) e.preventDefault(); }} @input=${() => { this.grow(); this.lookup(); if (this.split) this.split = null; }}></textarea>
        ${this.split ? html`
          <div class="buttons">
            <span>${t('capture.split_question')}</span>
            <button class="primary" @click=${() => this.submit(false)}>${t('capture.one_item')}</button>
            <button @click=${() => this.submit(true)}>${t('capture.n_items', { n: this.split.length })}</button>
          </div>` : nothing}
        <div class="capture-bar">
          <label class="iconbtn" title=${t('capture.camera')}>${icon.camera}
            <input type="file" accept="image/*" capture hidden @change=${(e) => this.addFiles(e)}></label>
          <label class="iconbtn" title=${t('capture.file')}>${icon.clip}
            <input type="file" multiple hidden @change=${(e) => this.addFiles(e)}></label>
          ${this.canRecord ? html`<button class="iconbtn capture-voice" ?disabled=${!!this.voice} title=${t('capture.voice_hint')} aria-label=${t('capture.voice_start')}
            @click=${() => this.startVoice()}>${icon.mic}</button>` : nothing}
          <button class="iconbtn capture-detail ${this.detail ? 'on' : ''}" title=${t('capture.detail_hint')} aria-pressed=${this.detail ? 'true' : 'false'}
            aria-label=${t('capture.detail')} @click=${() => this.setDetail(!this.detail)}>${icon.lines}</button>
          ${fileChips(this.files, (i) => { this.files = this.files.filter((_, j) => j !== i); })}
          <span class="capture-go">
          <span class="captured ${this.done ? 'show' : ''}" role="status">${this.done ? (this.waits ? t('offline.captured') : this.sent ? t('capture.sent', { name: this.sent }) : t('capture.done')) : ''}</span>
          <button ?disabled=${this.busy || this.to.startsWith('link:') || this.to.startsWith('user:')} title=${t('capture.clarify_hint')} @click=${() => this.submit(false, true)}>${t('capture.clarify')}</button>
          <button class="primary" ?disabled=${this.busy} @click=${() => this.submit()}>${t('capture.submit')}</button>
          </span>
        </div>
      </section>
      ${this.canRecord ? html`<p class="capture-speak ${this.voice ? 'on' : ''}">
        <button ?disabled=${this.busy} aria-label=${t(this.voice ? 'capture.voice_stop' : 'capture.voice_start')}
          @click=${() => (this.voice ? this.stopVoice(true) : this.startVoice())}>${this.voice ? html`<i></i>` : icon.mic}</button>
        <span>${t(this.voice ? 'capture.voice_stop' : 'capture.voice_start')}</span></p>` : nothing}
        ${this.voice ? html`
          <div class="capture-recording" role="status">
            <span class="rec-dot"></span>
            <span class="rec-time">${Math.floor(this.voice.seconds / 60)}:${String(this.voice.seconds % 60).padStart(2, '0')}</span>
            <span class="rec-note">${this.voice.failed ? t('capture.voice_failed', { why: this.voice.failed }) : t(this.voice.words ? 'capture.voice_words' : this.voice.sr ? 'capture.voice_listening' : 'capture.voice_recording')}</span>
            ${this.voice.words && navigator.mediaDevices?.getUserMedia && window.MediaRecorder ? html`<button class="rec-lang" title=${t('capture.voice_tape_hint')} @click=${() => this.recordToo()}>${t('capture.voice_tape')}</button>` : nothing}
            ${this.voice.sr && !this.voice.failed ? html`<button class="rec-lang" title=${t('capture.voice_lang_hint')} @click=${() => this.otherLang()}>${this.speechLang === 'de' ? t('capture.voice_lang_de') : t('capture.voice_lang_en')}</button>` : nothing}
            <button class="primary" @click=${() => this.stopVoice(true)}>${t('capture.voice_stop')}</button>
            <button class="iconbtn" title=${t('capture.voice_discard')} aria-label=${t('capture.voice_discard')} @click=${() => this.stopVoice(false)}>×</button>
          </div>` : nothing}
      <p class="capture-hint hint">${t(this.detail ? 'capture.hint_detail' : 'capture.hint')}</p>
      ${store.me?.version ? html`<p class="capture-version">gtd ${store.me.version}</p>` : nothing}
      ${store.me?.new ? html`<p class="capture-new">${t('capture.new_here')} <a href="help?doc=intro">${t('help.intro')}</a></p>` : nothing}
      ${this.similar?.length ? html`
        <section class="capture-similar">
          <label>${t('capture.similar')}</label>
          ${this.similar.map((h) => html`
            <div class="row">
              <span class="mark" data-kind=${h.kind} data-state=${h.state}></span>
              <a class="row-main" href=${'i/' + h.id}><span class="title">${h.title}</span>
                <span class="meta">${stateChip(h.state)}</span></a>
              <span class="row-actions"><button @click=${() => this.addTo(h)}>${t('capture.add_to')}</button></span>
            </div>`)}
        </section>` : nothing}`;
  }
}
customElements.define('gtd-capture', Capture);
