// Statistics of the pile of work: how many next actions there were to
// choose from, day by day, and how long one stays among them. The server
// counts; this page draws.
import { store } from './store.js';
import { t, fmtDate } from './i18n.js';
import { View, html, nothing, chips } from './widgets.js';
import { svg } from 'lit';

const H = 240;
const PAD = { l: 40, r: 14, t: 12, b: 26 };

// Round steps for an axis that ends at or above the largest value.
function axis(top) {
  const step = [1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000].find((s) => top / s <= 5) || 1000;
  const ticks = [];
  for (let v = 0; v <= Math.max(step, Math.ceil(top / step) * step); v += step) ticks.push(v);
  return ticks;
}

const days = (n) => (n < 10 ? String(n).replace('.', store.me?.lang === 'de' ? ',' : '.') : String(Math.round(n)));

class Stats extends View {
  static properties = { data: { state: true }, range: { state: true }, at: { state: true }, bar: { state: true } };

  constructor() {
    super();
    this.range = 90;
    this.at = -1;
    this.bar = -1;
  }

  async reload() {
    const res = await this.run(() => store.stats(this.range));
    if (res) this.data = res;
  }

  // The drawing is as wide as the page allows, so that its text keeps its
  // size on a phone: fewer pixels, not smaller letters.
  get wide() { return window.innerWidth >= 700; }

  tile(value, label, note) {
    return html`<div class="stat-tile"><b>${value}</b><span>${label}</span>${note ? html`<small>${note}</small>` : nothing}</div>`;
  }

  // The day's count as a line, with the day's lowest and highest as a wash
  // behind it. One series, so no legend: the heading says what it is.
  overTime(d) {
    const rows = d.days;
    const W = this.wide ? 860 : 380;
    const ticks = axis(Math.max(1, ...rows.map((r) => r.max)));
    const top = ticks[ticks.length - 1];
    const x = (i) => PAD.l + (rows.length < 2 ? 0 : (i * (W - PAD.l - PAD.r)) / (rows.length - 1));
    const y = (v) => PAD.t + (1 - v / top) * (H - PAD.t - PAD.b);
    const line = rows.map((r, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(r.end).toFixed(1)}`).join('');
    const band = rows.map((r, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(r.max).toFixed(1)}`).join('')
      + rows.map((r, i) => `L${x(rows.length - 1 - i).toFixed(1)},${y(rows[rows.length - 1 - i].min).toFixed(1)}`).join('') + 'Z';
    const every = Math.max(1, Math.round(rows.length / (this.wide ? 6 : 3)));
    const move = (e) => {
      const box = e.currentTarget.getBoundingClientRect();
      const px = ((e.clientX - box.left) / box.width) * W;
      this.at = Math.max(0, Math.min(rows.length - 1, Math.round(((px - PAD.l) / (W - PAD.l - PAD.r)) * (rows.length - 1))));
    };
    const r = rows[this.at];
    return html`
      <div class="chart">
        <svg viewBox="0 0 ${W} ${H}" role="img" aria-label=${t('stats.over_time')} @pointermove=${move} @pointerleave=${() => { this.at = -1; }}>
          ${ticks.map((v) => svg`<line class="grid" x1=${PAD.l} x2=${W - PAD.r} y1=${y(v)} y2=${y(v)}></line>
            <text class="tick" x=${PAD.l - 8} y=${y(v) + 4} text-anchor="end">${v}</text>`)}
          ${rows.map((row, i) => (i % every === 0 ? svg`<text class="tick" x=${x(i)} y=${H - 6} text-anchor=${i === 0 ? 'start' : 'middle'}>${fmtDate(row.day).replace(/,? ?\d{4}$/, '')}</text>` : nothing))}
          <path class="band" d=${band}></path>
          <path class="line" d=${line}></path>
          <circle class="dot" cx=${x(rows.length - 1)} cy=${y(rows[rows.length - 1].end)} r="4.5"></circle>
          <text class="value" x=${x(rows.length - 1) - 8} y=${y(rows[rows.length - 1].end) - 9} text-anchor="end">${rows[rows.length - 1].end}</text>
          ${r ? svg`<line class="cross" x1=${x(this.at)} x2=${x(this.at)} y1=${PAD.t} y2=${H - PAD.b}></line>
            <circle class="dot" cx=${x(this.at)} cy=${y(r.end)} r="4.5"></circle>` : nothing}
        </svg>
        ${r ? html`<div class="chart-tip" style=${`left:${(x(this.at) / W) * 100}%`}>
          <b>${r.end}</b> ${t('stats.tip_end')}<br><span>${fmtDate(r.day)}</span><br>
          <span>${t('stats.tip_range', { min: r.min, max: r.max })} · ${t('stats.tip_flow', { in: r.in, out: r.out })}</span></div>` : nothing}
      </div>`;
  }

  // How long actions stayed: one column per span of days.
  spans(d) {
    const rows = d.buckets;
    const W = this.wide ? 860 : 380;
    const ticks = axis(Math.max(1, ...rows.map((r) => r.n)));
    const top = ticks[ticks.length - 1];
    const slot = (W - PAD.l - PAD.r) / rows.length;
    const bw = Math.min(24, slot - 2);
    const y = (v) => PAD.t + (1 - v / top) * (H - PAD.t - PAD.b);
    const name = (b) => (b.to ? (b.from === 0 ? (this.wide ? t('stats.under', { n: b.to }) : '<' + b.to) : t('stats.span', { from: b.from, to: b.to })) : (this.wide ? t('stats.over', { n: b.from }) : b.from + '+'));
    const col = (b, i) => {
      const cx = PAD.l + slot * (i + 0.5);
      const h = H - PAD.b - y(b.n);
      const r = Math.min(4, h);
      return svg`<g @pointerenter=${() => { this.bar = i; }} @pointerleave=${() => { this.bar = -1; }}>
        <rect class="hit" x=${PAD.l + slot * i} y=${PAD.t} width=${slot} height=${H - PAD.t - PAD.b}></rect>
        ${b.n ? svg`<path class="bar ${this.bar === i ? 'on' : ''}" d=${`M${cx - bw / 2},${H - PAD.b}V${y(b.n) + r}q0,${-r} ${r},${-r}h${bw - 2 * r}q${r},0 ${r},${r}V${H - PAD.b}Z`}></path>
          <text class="value" x=${cx} y=${y(b.n) - 6} text-anchor="middle">${b.n}</text>` : nothing}
        <text class="tick" x=${cx} y=${H - 6} text-anchor="middle">${name(b)}</text></g>`;
    };
    return html`
      <div class="chart">
        <svg viewBox="0 0 ${W} ${H}" role="img" aria-label=${t('stats.stayed')}>
          ${ticks.map((v) => svg`<line class="grid" x1=${PAD.l} x2=${W - PAD.r} y1=${y(v)} y2=${y(v)}></line>
            <text class="tick" x=${PAD.l - 8} y=${y(v) + 4} text-anchor="end">${v}</text>`)}
          ${rows.map(col)}
        </svg>
        ${this.bar >= 0 ? html`<div class="chart-tip" style=${`left:${((PAD.l + slot * (this.bar + 0.5)) / W) * 100}%`}>
          <b>${rows[this.bar].n}</b> ${t('stats.tip_actions')}<br><span>${name(rows[this.bar])} ${t('stats.days_unit')}</span></div>` : nothing}
      </div>`;
  }

  render() {
    const d = this.data;
    if (!d) return nothing;
    const s = d.stayed;
    const o = d.open;
    return html`
      <header class="bar"><h1>${t('stats.title')}</h1></header>
      <div class="stat-filter">${chips([30, 90, 365].map((n) => ({ value: String(n), text: t('stats.last', { n }) })), [String(this.range)], (v) => { this.range = Number(v); this.reload(); })}</div>
      <p class="hint">${t('stats.about')}</p>
      <div class="stat-tiles">
        ${this.tile(d.now, t('stats.now'))}
        ${this.tile(d.lowest.end, t('stats.lowest'), fmtDate(d.lowest.day))}
        ${this.tile(d.highest.end, t('stats.highest'), fmtDate(d.highest.day))}
        ${this.tile(s.n ? days(s.p50) : '–', t('stats.p50'), t('stats.days_unit'))}
        ${this.tile(s.n ? days(s.p95) : '–', t('stats.p95'), t('stats.days_unit'))}
        ${this.tile(s.n ? days(s.max) : '–', t('stats.longest'), t('stats.days_unit'))}
      </div>
      <h2>${t('stats.over_time')}</h2>
      <p class="hint">${t('stats.over_time_hint')}</p>
      ${this.overTime(d)}
      <h2>${t('stats.stayed')}</h2>
      <p class="hint">${s.n ? t('stats.stayed_hint', { n: s.n, mean: days(s.mean) }) : t('stats.stayed_none')}</p>
      ${s.n ? this.spans(d) : nothing}
      <p class="hint">${o.n ? t('stats.open_hint', { n: o.n, p50: days(o.p50), p95: days(o.p95), max: days(o.max) }) : nothing}</p>
      <details class="stat-table"><summary>${t('stats.table')}</summary>
        <table><thead><tr><th>${t('stats.col_day')}</th><th>${t('stats.col_min')}</th><th>${t('stats.col_max')}</th><th>${t('stats.col_end')}</th><th>${t('stats.col_in')}</th><th>${t('stats.col_out')}</th></tr></thead>
          <tbody>${[...d.days].reverse().map((r) => html`<tr><td>${fmtDate(r.day)}</td><td>${r.min}</td><td>${r.max}</td><td>${r.end}</td><td>${r.in}</td><td>${r.out}</td></tr>`)}</tbody></table>
      </details>`;
  }
}
customElements.define('gtd-stats', Stats);
