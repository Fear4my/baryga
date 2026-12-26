'use strict';
// Окно программы. Берёт состояние у Go-части через /api/state и рисует его.

const $ = s => document.querySelector(s);
const main = $('#main');
let S = null, items = [], byId = {};
let view = 'deals', sel = null, chosen = false, kept = null, itemView = null, lastFresh = null, showFar = false, showSmall = false, mode = 'flip';
const F = { q: '', cat: '', sort: 'best', aq: '' };

const CATS = { art: 'Артефакты', weapon: 'Оружие', armor: 'Броня', attach: 'Обвесы и модули', ammo: 'Патроны и гранаты',
  supply: 'Еда и медицина', bags: 'Контейнеры и рюкзаки', misc: 'Ресурсы', other: 'Прочее' };
const QUAL = ['обычный', 'необычный', 'особый', 'редкий', 'исключительный', 'легендарный', 'уникальный'];
const QRANK = ['default', 'newbie', 'stalker', 'veteran', 'master', 'legend', 'legend'];
const REG = { RU: 'Россия', EU: 'Европа', NA: 'Северная Америка', SEA: 'Юго-Восточная Азия', NEA: 'Северо-Восточная Азия' };
const PAINTS = { green: ['Подъездная зелёная', '#1c4744'], blue: ['Больничная синяя', '#24476a'], pink: ['Розовая', '#863f64'], graphite: ['Графит', '#363b40'], black: ['Чёрная', '#000'] };
// Цвета редкости, как в игре. У снаряжения цвет зависит от предмета, у артефактов от качества.
const RANKS = { default: 'Белое', newbie: 'Зелёное', stalker: 'Синее', veteran: 'Розовое', master: 'Красное', legend: 'Жёлтое' };
const RORD = Object.keys(RANKS);

// ---------- мелочи ----------
const esc = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const nb = '\u00a0';
const num = n => Math.round(Math.abs(n)).toString().replace(/\B(?=(\d{3})+$)/g, nb);
const rub = n => (n < 0 ? '−' : '') + num(n) + nb + '₽';
const plus = n => (n < 0 ? '−' : '+') + num(n) + nb + '₽';
const dec = (x, d) => (d ? x.toFixed(d).replace(/\.?0+$/, '') : x.toFixed(0)).replace('.', ',');
function short(n) {
  const a = Math.abs(n), s = n < 0 ? '−' : '';
  if (a >= 1e9) return s + dec(a / 1e9, 2) + nb + 'млрд';
  if (a >= 1e6) return s + dec(a / 1e6, a >= 1e8 ? 0 : a >= 1e7 ? 1 : 2) + nb + 'млн';
  return s + num(a);
}
function plural(n, one, few, many) {
  const a = n % 10, b = n % 100;
  return a === 1 && b !== 11 ? one : a >= 2 && a <= 4 && (b < 12 || b > 14) ? few : many;
}
// «2кк», «500к», «1,5 млн», «300 000» превращает в число
function parseMoney(t) {
  t = t.toLowerCase().replace(/[\s\u00a0₽_']/g, '').replace(/руб\.?|р\.?$/g, '').replace(',', '.');
  const m = t.match(/^(\d+(?:\.\d+)?)(ккк|kkk|млрд|кк|kk|млн|лям|м|m|к|k|тыс)?\.?$/);
  if (!m) return null;
  const k = { 'ккк': 1e9, kkk: 1e9, 'млрд': 1e9, 'кк': 1e6, kk: 1e6, 'млн': 1e6, 'лям': 1e6, 'м': 1e6, m: 1e6, 'к': 1e3, k: 1e3, 'тыс': 1e3 }[m[2]] || 1;
  return Math.round(parseFloat(m[1]) * k);
}
const pct = p => (p >= 10 ? Math.round(p) : dec(p, 1)) + '%';
function dur(h) {
  if (h < 1) return 'меньше часа';
  if (h < 36) return '~' + Math.round(h) + nb + 'ч';
  const d = Math.round(h / 24);
  return d > 30 ? '30+ дней' : '~' + d + nb + plural(d, 'день', 'дня', 'дней');
}
function left(ms) {
  const m = Math.max(0, (ms - Date.now()) / 6e4);
  return m < 60 ? Math.round(m) + nb + 'мин' : Math.floor(m / 60) + nb + 'ч';
}
const when = t => new Date(t).toLocaleString('ru', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const variant = (q, p) => [q > 0 || (q === 0 && p >= 0) ? QUAL[q] : '', p > 0 ? '+' + p : ''].filter(Boolean).join(' ');
const POINTED = ['art', 'weapon', 'armor']; // бывают заточенными
const brief = v => v >= 1e6 ? dec(v / 1e6, 2) + nb + 'млн' : v >= 1e4 ? num(Math.round(v / 1e3)) + nb + 'тыс.' : num(v);
const isNew = id => id[0] === '?'; // вещь уже есть в игре, а в официальной базе ещё нет
const nameOf = id => byId[id] ? byId[id].n : isNew(id) ? id.slice(1) : id;
const PROTO = 'dm6l2'; // протоартефакт: редкость есть, а точить его нельзя
const MODULE = '1pyq'; // у всех оружейных модулей один номер, а имя у каждого своё
const titleOf = d => d.name || nameOf(d.id);
const graded = id => (byId[id] || {}).c === 'art' || id === MODULE || id === '9yow'; // цвет зависит от качества
const rankName = (id, q) => (graded(id) && q >= 0 ? QRANK[q] : (byId[id] || {}).r) || 'default';
const rankNo = d => RORD.indexOf(rankName(d.id, d.q));
const rankChips = (k, on, label) => `<div class="rks" role="group" aria-label="${label}">${RORD.map(r => `<button class="rk rk-${r}" data-rank="${k}:${r}" aria-pressed="${on.includes(r)}">${RANKS[r]}</button>`).join('')}</div>`;
function slot(id, q) {
  const it = byId[id] || {}, shot = !it.i && [...S.wallet.hold, ...S.wallet.sold].find(p => p.id === id && p.pic);
  return `<span class="slot rk-${esc(rankName(id, q))}">${it.i ? `<img src="/icons/${esc(id)}.webp" alt="" loading="lazy">` : shot ? `<img src="data:image/png;base64,${esc(shot.pic)}" alt="">` : ''}</span>`;
}
const subOf = d => [graded(d.id) || d.p > 0 ? variant(d.q, d.p) : '', d.to ? `точить до${nb}+${d.to}` : '', d.amount > 1 ? num(d.amount) + nb + 'шт.' : ''].filter(Boolean).join(', ');

async function post(name, body) {
  const r = await fetch('/api/' + name, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({ error: 'Программа не ответила' }));
  if (!r.ok) throw new Error(j.error || 'Не вышло');
  return j.ok;
}
let updating = false, skipped = '';
let toastT;
function toast(text, undo, bad, long, label) {
  const t = $('#toast');
  t.innerHTML = '<span>' + esc(text) + '</span>';
  t.className = 'on' + (bad ? ' bad' : '');
  if (undo) {
    const b = document.createElement('button');
    b.className = 'link'; b.textContent = label || 'Отменить';
    b.onclick = () => { t.className = ''; undo(); };
    t.append(b);
  }
  clearTimeout(toastT);
  toastT = setTimeout(() => { t.className = ''; }, long ? 15000 : undo ? 8000 : bad ? 6000 : 3500);
}
async function act(fn) { try { await fn(); } catch (e) { toast(e.message, null, true); } }

let audio;
addEventListener('pointerdown', () => { try { audio = audio || new AudioContext(); if (audio.state === 'suspended') audio.resume(); } catch (e) { /* звука нет */ } });
function beep() {
  try {
    audio = audio || new AudioContext();
    if (audio.state === 'suspended') audio.resume();
    [[880, 0], [1318, .11]].forEach(([f, t]) => {
      const o = audio.createOscillator(), g = audio.createGain(), at = audio.currentTime + t;
      o.type = 'triangle'; o.frequency.value = f;
      g.gain.setValueAtTime(0, at); g.gain.linearRampToValueAtTime(.12, at + .01); g.gain.exponentialRampToValueAtTime(.001, at + .3);
      o.connect(g).connect(audio.destination); o.start(at); o.stop(at + .32);
    });
  } catch (e) { /* без звука тоже можно */ }
}

const FATS = { kassa: 'Касса', monety: 'Монеты', fanfara: 'Фанфары', gong: 'Гонг' };
let fatAudio;
function fatPlay(name) {
  if (fatAudio) fatAudio.pause();
  fatAudio = new Audio('/api/sound?name=' + name);
  return fatAudio.play().catch(() => beep());
}

// ---------- одна вкладка ----------
// Программа при запуске открывает страницу, и раньше старые вкладки копились. Теперь
// вкладки договариваются между собой: остаётся та, на которую смотрят, а если таких
// нет, то самая новая. Остальные закрываются сами.
const inWindow = location.hash === '#window'; // не вкладка, а отдельное окно
const tab = { id: Math.random(), at: Date.now() };
let gone = false;
const tabs = new BroadcastChannel('baryga');
const tellTabs = say => tabs.postMessage({ say, id: tab.id, at: tab.at, seen: !document.hidden });
tabs.onmessage = e => {
  const x = e.data, seen = !document.hidden;
  if (gone || !x || x.id === tab.id) return;
  if (x.seen !== seen ? x.seen : x.at !== tab.at ? x.at > tab.at : x.id > tab.id) leave();
  else if (x.say === 'hi') tellTabs('here');
};
function leave() {
  gone = true; clearTimeout(retry); if (es) es.close();
  window.close(); // браузер разрешает это вкладке, которую открыла программа, а не человек
  setTimeout(() => {
    const win = S && S.config.appWindow;
    document.body.innerHTML = win ? '<div class="twin"><h1>Барыч открыт в отдельном окне</h1><p>Эту вкладку можно закрыть. Вернуть Барыча в браузер можно в настройках.</p></div>'
      : '<div class="twin"><h1>Барыч открыт в другой вкладке</h1><p>Эту можно закрыть.</p><button class="btn">Показывать здесь</button></div>';
    if (!win) $('.twin button').onclick = () => location.reload();
  }, 600);
}

// ---------- обновление ----------
let loading = false, again = false, lastBeep = 0, lost = '', lastAlert = null, lastFat = null, es = null, hiddenAt = 0, retry = 0;
function connect() {
  if (gone || (es && es.readyState !== 2)) return;
  if (es) es.close();
  es = new EventSource('/api/events' + (inWindow ? '?w=1' : ''));
  // Пока вкладка не на виду, обновляемся редко, чтобы не грузить компьютер.
  es.onmessage = () => { if (!document.hidden || Date.now() - hiddenAt > 10000) { hiddenAt = Date.now(); refresh(); } };
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
async function refresh() {
  if (gone) return;
  if (loading) { again = true; return; }
  loading = true;
  try {
    const r = await fetch('/api/state');
    if (r.status === 403) { lost = 'old'; banner(); }
    if (r.ok) {
      const was = S && S.app;
      S = await r.json();
      if (gone) return;
      if (inWindow ? !S.config.appWindow : S.config.appWindow && S.window) return leave(); // человек выбрал другое в настройках
      if (was && was !== S.app) { sessionStorage.fresh = 1; return location.reload(); } // программа обновилась
      if (sessionStorage.fresh) { delete sessionStorage.fresh; toast(`Готово, теперь у тебя версия ${S.app}`, null, false, true); }
      lost = ''; connect();
      const own = S.config.hasOverlay && S.config.overlay; // тогда о жирном лоте программа звучит сама
      if (lastFat !== null && S.fats > lastFat && S.config.sound) { lastBeep = Date.now(); if (!own) fatPlay(S.config.fatSound); }
      lastFat = S.fats;
      if (lastFresh !== null && S.fresh > lastFresh && S.config.sound && Date.now() - lastBeep > 15000) { lastBeep = Date.now(); beep(); }
      lastFresh = S.fresh;
      if (lastAlert === null) lastAlert = Math.max(0, ...S.alerts.map(a => a.seq));
      const news = S.alerts.filter(a => a.seq > lastAlert && a.id); // без предмета это об обновлении, для него есть полоса
      if (news.length && !document.hidden) {
        const a = news[news.length - 1]; lastAlert = a.seq;
        toast(`${titleOf(a)}: ${a.head.toLowerCase()}. ${a.text}`, a.key ? () => { mode = 'flip'; sel = a.key; chosen = true; F.q = F.cat = ''; go('deals'); const r = main.querySelector('.row[aria-pressed=true]'); if (r) r.scrollIntoView({ block: 'center' }); } : null, false, true, 'Показать');
      }
      document.title = S.wallet.mail ? `На почте ${short(S.wallet.mail)} · Барыч` : 'Барыч'; // видно и с соседней вкладки
      if (!document.hidden) paint();
    }
  } catch (e) {
    if (!lost && S) { lost = 'gone'; banner(); }
    clearTimeout(retry); retry = setTimeout(refresh, 2000);
  }
  loading = false;
  if (again) { again = false; refresh(); }
}

// ---------- что сейчас фармить ----------
const over = f => `на${nb}${pct(f.percent)} дороже обычного`;
function farmBar() {
  const b = $('#farm'), up = S.farmUp;
  const st = up.find(f => f.stash), one = up.filter(f => !f.stash);
  const parts = [];
  if (st) parts.push(`<p><strong>Сейчас выгодно бегать тайники.</strong> Хлам и топливо оттуда берут ${over(st)}, сильнее всего ${st.top.map(f => `${esc(nameOf(f.id))}${nb}+${pct(f.percent)}`).join(', ')}.</p>`);
  if (one.length) {
    const f = one[0], rest = one.slice(1, 4);
    parts.push(`<p><strong>Сейчас выгодно фармить: ${esc(nameOf(f.id))}.</strong> Берут по ${rub(f.now)}, это ${over(f)}.${rest.length ? ' Ещё ' + rest.map(x => `${esc(nameOf(x.id))}${nb}+${pct(x.percent)}`).join(', ') + '.' : ''}</p>`);
  }
  const h = parts.length ? `<div>${parts.join('')}</div><button data-act="farmhide" aria-label="Закрыть подсказку" title="Закрыть на полдня">×</button>` : '';
  if (b.dataset.h !== h) { b.innerHTML = h; b.dataset.h = h; }
  b.hidden = !h || (view === 'farm' && !itemView); // на вкладке «Фарм» то же самое видно и так
}

// Сколько запросов к аукциону осталось. Живёт в настройках и обновляется само.
function paintLimits() {
  const p = $('#lim'), l = S.limits;
  if (!p) return;
  const left = S.config.paused ? '' : ` За последнюю минуту сделал <strong class="num">${num(l.used)}</strong>.`;
  p.innerHTML = l.max ? `Аукцион разрешает <strong class="num">${num(l.max)}</strong> ${plural(l.max, 'запрос', 'запроса', 'запросов')} в минуту, это примерно ${dec(l.max / 60, 1)} в секунду. Сейчас осталось <strong class="num">${num(l.left)}</strong>.${left}`
    : `Сколько запросов в минуту разрешает аукцион, узнаю с первым ответом.${left}`;
}
function paint() {
  document.documentElement.dataset.paint = S.config.paint;
  document.querySelectorAll('nav button').forEach(b => {
    const on = !itemView && b.dataset.go === view;
    on ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current');
  });
  const seen = S.wallet.seen && Date.now() - S.wallet.seen < 864e5;
  const lab = document.querySelector('.cash label');
  lab.textContent = seen ? 'Вижу в кармане' : 'В кармане';
  lab.title = seen ? 'Прочитано с экрана ' + when(S.wallet.seen) : '';
  const n = S.wallet.hold.length, got = S.wallet.mail;
  $('#stockN').hidden = !n && !got; $('#stockN').textContent = !got ? n : '+' + (got < 1e6 ? Math.max(1, Math.round(got / 1e3)) + 'к' : short(got)); // коротко, чтобы влез баланс
  $('#stockN').className = got || S.wallet.hold.some(p => p.told) ? 'hot' : '';
  const c = $('#cashIn');
  if (document.activeElement !== c) { c.value = S.wallet.known ? rub(S.wallet.balance) : ''; $('#cashOk').hidden = true; }
  $('#soundB').textContent = S.config.sound ? 'Выключить звук' : 'Включить звук';
  $('#pauseB').textContent = S.config.paused ? 'Продолжить поиск' : 'Пауза';
  const busy = S.lastId ? `, последний: ${esc(nameOf(S.lastId))}` : '';
  const wait = S.left < 1.5 ? 'около минуты' : 'минут ' + num(Math.ceil(S.left));
  $('#status').innerHTML = S.build && S.build.look ? 'Ищу артефакты для сборки, остальной аукцион ждёт' : S.config.paused ? 'Поиск на паузе' : `Проверено ${num(S.scanned)} из ${num(S.total)} предметов${S.scanned < S.total ? S.left ? `, на остальные уйдёт ${wait}` : ', ищу дальше' : S.stale ? `, освежаю с прошлого раза, осталось ${num(S.stale)}${S.left ? ', это ' + wait : ''}` : S.never ? `, ещё ${num(S.never)} на аукционе не бывает` : ''}${busy}`;
  banner(); farmBar();
  paintLimits();
  if (itemView) return;
  if (listy()) relist();
  else if (view !== 'setup' && !(main.contains(document.activeElement) && /INPUT|SELECT/.test(document.activeElement.tagName))) paintPage();
}

// Полоса о новой версии. Живёт отдельно от ошибок, чтобы они её не закрывали.
const moving = () => S && lost !== 'quit' && S.update.found && (S.update.busy || (lost && updating));
function updateBar() {
  const b = $('#update'), up = S.update;
  let h = '';
  if (moving()) h = `<p><strong>${lost ? 'Ставлю новую версию и перезапускаюсь…' : `Качаю версию ${esc(up.found)}, готово ${up.percent}%`}</strong></p><i style="width:${lost ? 100 : up.percent}%"></i>`;
  else if (lost) h = '';
  else if (up.err) h = `<p><strong>Не обновился.</strong> ${esc(up.err)}. <a href="${esc(up.page)}" target="_blank" rel="noopener noreferrer">Скачать руками</a></p><button class="btn" data-act="update">Ещё раз</button>`;
  else if (up.found && skipped !== up.found) h = `<p><strong>Вышла версия ${esc(up.found)}.</strong> ${esc(up.notes.split('\n')[0].slice(0, 160))}</p><button class="link" data-act="skip">Потом</button><button class="btn" data-act="update">Обновить сейчас</button>`;
  if (b.dataset.h !== h) { b.innerHTML = h; b.dataset.h = h; }
  b.hidden = !h;
}
function banner() {
  const b = $('#banner');
  let h = '', bad = false;
  updateBar();
  if (lost === 'quit') h = '<strong>Барыч выключен.</strong> Вкладку можно закрыть. Чтобы вернуться, запусти Baryga.exe.';
  else if (lost && moving()) h = '';
  else if (lost) { bad = true; h = lost === 'old' ? 'Эта вкладка осталась от прошлого раза. Закрой её и запусти Baryga.exe.' : 'Программа закрыта. Запусти Baryga.exe, и всё продолжится.'; }
  else if (S.problem === 'key') { bad = true; h = 'Аукцион не принял ключ. <button class="link" data-go="setup">Вставить заново</button>'; }
  else if (S.problem === 'access') { bad = true; h = 'Ключ верный, но доступ к аукциону закрыт. Проверь в боте, одобрена ли заявка.'; }
  else if (S.problem === 'net') { bad = true; h = 'Аукцион сейчас не отвечает: ' + esc(S.netErr) + '. Пробую снова каждые несколько секунд.'; }
  else if (S.problem === 'part') h = 'Аукцион сейчас отдаёт только часть лотов, поэтому артефакты, оружие и броню пока не проверяю: могу ошибиться с ценой.';
  else if (S.hookErr) { bad = true; h = 'Дискорд не получил сообщение: ' + esc(S.hookErr) + '.'; }
  else if (S.demo) h = '<span><strong>Это демо, цены и лоты выдуманные.</strong> Чтобы увидеть настоящий аукцион, вставь ключ.</span><button class="link" data-go="setup">Вставить ключ</button>';
  if (b.dataset.h !== h) { b.innerHTML = h; b.dataset.h = h; }
  b.hidden = !h; b.className = bad ? 'bad' : '';
}

function go(v) { view = v; itemView = null; sel = v === 'deals' ? sel : null; chosen = chosen && !!sel; main.innerHTML = ''; main.dataset.v = ''; paint(); if (!listy()) paintPage(); }
// Страницы, где слева лоты, а справа чек.
const listy = () => view === 'deals' || view === 'liquid';
const relist = () => view === 'liquid' ? paintLiquid() : paintDeals();

// ---------- сделки ----------
const SORTS = '<option value="best">Сначала лучшие для роста</option><option value="profit">По прибыли в рублях</option><option value="percent">По проценту</option><option value="fast">Быстрее всего уйдут</option><option value="cheap">Сначала дешёвые</option><option value="rare">Сначала редкие</option><option value="fresh">Только что найденные</option>';
const pool = () => view === 'liquid' ? S.artLots : mode === 'sharp' ? S.sharps : S.deals.concat(S.small);
// Лот, который человек выбрал сам, не подменяем другим, даже если он пропал из
// списка: скорее всего, его только что купили в игре и сейчас нажмут «Купил».
const listed = () => pool().find(d => d.key === sel);
function picked() {
  const d = listed();
  if (d && chosen) kept = d;
  return d || (chosen && kept && kept.key === sel && !S.wallet.hold.some(p => p.dealKey === sel) ? kept : undefined);
}
function filtered() {
  const liq = view === 'liquid', q = (liq ? F.aq : F.q).trim().toLowerCase().replace(/ё/g, 'е');
  const l = pool().filter(d => {
    const it = byId[d.id] || { n: '', e: '' };
    return (liq || !F.cat || mode === 'sharp' || it.c === F.cat) && (!q || (it.n + ' ' + it.e + ' ' + (d.name || '')).toLowerCase().replace(/ё/g, 'е').includes(q));
  });
  const by = { profit: (a, b) => b.profit - a.profit, percent: (a, b) => b.percent - a.percent, fast: (a, b) => a.hours - b.hours,
    rare: (a, b) => rankNo(b) - rankNo(a) || b.profit - a.profit, fresh: (a, b) => b.found - a.found, cheap: (a, b) => a.buy - b.buy }[F.sort];
  return by ? l.slice().sort(by) : l;
}
function row(d) {
  const far = S.wallet.known && !d.afford;
  const miss = d.buy - S.spendable;
  return `<button class="row${far ? ' far' : ''}" data-key="${esc(d.key)}" aria-pressed="${sel === d.key}">
    ${slot(d.id, d.q)}
    <span><span class="name">${esc(titleOf(d))}</span><br>${d.fat ? '<b class="fat">жирный</b>' : ''}<span class="sub">${esc(subOf(d)) || CATS[(byId[d.id] || {}).c] || ''}</span></span>
    <span class="r num">${short(d.buy)}${far ? `<br><span class="sub">ещё ${short(miss)}</span>` : ''}</span>
    <span class="r num">${short(d.sellTotal)}</span>
    <span class="r"><span class="win">+${short(d.profit)}</span><br><span class="sub num">${pct(d.percent)}</span></span>
    <span class="r dim num">${d.hours < 1 ? '&lt;1' + nb + 'ч' : dur(d.hours)}</span></button>`;
}
const blurryHTML = () => S.badLots ? `<div class="group blur"><p><strong>Не разобрал твои лоты: ${num(S.badLots)}.</strong> Наведи курсор куда-нибудь в сторону от списка и нажми ${esc(S.config.overlayKey)} ещё раз. Если не поможет, скинь эту картинку тому, от кого у тебя Барыч.</p><img src="/api/blurry?t=${S.blurry}" alt="Список лотов, вырезанный с экрана"></div>` : `<div class="group blur"><p><strong>Вижу строку с деньгами, но цифры не разобрал.</strong> Впиши баланс наверху, а эту картинку скинь тому, от кого у тебя Барыч: по ней можно научить её читать.</p><img src="/api/blurry?t=${S.blurry}" alt="Строка с деньгами, вырезанная с экрана"></div>`;
function paintDeals() {
  if (main.dataset.v !== 'deals') {
    main.dataset.v = 'deals';
    main.innerHTML = `<div class="deals">
      <div class="filters">
        <div class="seg" role="group" aria-label="Что искать"><button data-mode="flip" aria-pressed="${mode === 'flip'}">Перепродать</button><button data-mode="sharp" aria-pressed="${mode === 'sharp'}">Заточить</button></div>
        <input class="in" type="search" id="fq" placeholder="Найти предмет" aria-label="Найти предмет" autocomplete="off">
        <select class="in" id="fcat" aria-label="Категория"${mode === 'sharp' ? ' hidden' : ''}><option value="">Все категории</option>${Object.entries(CATS).map(([k, v]) => `<option value="${k}">${v}</option>`).join('')}</select>
        <select class="in" id="fsort" aria-label="Порядок">${SORTS}</select>
        <div class="rkw"${mode === 'sharp' ? ' hidden' : ''}><span>Снаряжение</span><span id="franks"></span></div>
        <div class="rkw"${mode === 'sharp' ? '' : ' hidden'}><label for="shto">Точить до</label><select class="in" id="shto" data-shto>${[5, 10, 15].map(n => `<option value="${n}"${S.config.sharpTo === n ? ' selected' : ''}>+${n}</option>`).join('')}</select><label for="shc">Заточка одного мне стоит</label><input class="in" id="shc" data-n="sharpCost" placeholder="0" value="${S.config.sharpCost ? num(S.config.sharpCost) : ''}"><span>₽</span></div>
      </div>
      <div class="cols"><span></span><span>Лот</span><span>Купить</span><span>Продать</span><span>Прибыль</span><span>Уйдёт за</span></div>
      <div class="list scroll" id="list"></div></div>
      <aside class="side scroll" id="side" aria-label="Расчёт"></aside>`;
    $('#fq').value = F.q; $('#fcat').value = F.cat; $('#fsort').value = F.sort;
    $('#fq').oninput = e => { F.q = e.target.value; paintDeals(); };
    $('#fcat').onchange = e => { F.cat = e.target.value; paintDeals(); };
    $('#fsort').onchange = e => { F.sort = e.target.value; paintDeals(); };
  }
  const rk = S.config.gearRanks.join();
  if ($('#franks').dataset.v !== rk) { $('#franks').dataset.v = rk; $('#franks').innerHTML = rankChips('gearRanks', S.config.gearRanks, 'Какое снаряжение показывать'); }
  const all = filtered();
  if (mode === 'sharp') return paintSharp(all);
  const tiny = new Set(S.small.map(d => d.key));
  putDeals(all.filter(d => !tiny.has(d.key)), all.filter(d => tiny.has(d.key)));
}
// Раскладывает лоты по полкам: что брать сейчас, что тоже по карману и на что пока не хватает.
function putDeals(all, small) {
  const known = S.wallet.known, liq = view === 'liquid', flt = liq ? F.aq : F.q || F.cat;
  const left = S.left ? `Полный круг займёт ещё ${S.left < 1.5 ? 'около минуты' : `минут ${num(Math.ceil(S.left))}`}, находки появляются по дороге.` : '';
  const plan = all.filter(d => d.plan), fat = all.filter(d => d.fat && d.afford && !d.plan), can = all.filter(d => d.afford && !d.plan && !d.fat), far = all.filter(d => !d.afford);
  let h = '';
  if (fat.length) h += '<div class="group"><h2>Жирные лоты</h2><p>Тут хорошо и в процентах, и в рублях.</p></div>' + fat.map(row).join('');
  if (plan.length) {
    const cost = plan.reduce((s, d) => s + d.buy, 0), win = plan.reduce((s, d) => s + d.profit, 0);
    h += `<div class="group"><h2>Бери сейчас</h2><p>${plan.length} ${plural(plan.length, 'лот', 'лота', 'лотов')} за <strong>${rub(cost)}</strong>. Когда продашь, вернётся ${rub(cost + win)}, чистыми <strong>${plus(win)}</strong>.</p></div>` + plan.map(row).join('');
  }
  if (!known) h += '<div class="group"><h2>Сколько у тебя денег?</h2><p>Впиши баланс, и я отберу лоты, которые ты потянешь.' + (S.config.hasOverlay && S.config.overlay && S.config.readMoney ? ' Или открой в игре инвентарь и нажми ' + S.config.overlayKey + ', я увижу сам.' : '') + ' <button class="link" data-act="cash">Вписать</button></p></div>';
  if (can.length) h += `<div class="group"><h2>${known ? plan.length ? 'Тоже по карману' : 'По карману' : 'Выгодные лоты'}</h2></div>` + can.map(row).join('');
  if (far.length) {
    const open = showFar || (!plan.length && !can.length && !fat.length);
    const list = F.sort === 'best' ? far.slice().sort((a, b) => a.buy - b.buy) : far;
    h += `<div class="group"><h2>Пока не потянуть</h2><p>${far.length} ${plural(far.length, 'лот дороже', 'лота дороже', 'лотов дороже')}, чем есть на закупку. Ближе всего к тебе те, что сверху.</p></div>` +
      (open ? list.map(row).join('') : `<div class="more"><button class="btn sec" data-act="far">Показать</button></div>`);
  }
  if (known && !plan.length && !can.length && !fat.length && !flt) {
    const near = far.slice().sort((a, b) => a.buy - b.buy)[0];
    const start = S.scanned < S.total * .3;
    h = `<div class="empty"><h2>${start ? 'Ищу, что тебе по карману' : 'Пока ничего по карману'}</h2>
      <p>На закупку сейчас ${rub(S.spendable)}, лоты ищу с прибылью от ${liq ? dec(S.config.artPercent, 1) + '%' : rub(S.minProfitNow)}. Проверил ${num(S.scanned)} из ${num(S.total)} предметов. ${left}</p>
      ${near ? `<p>Самый близкий вход: ${esc(titleOf(near))} за ${rub(near.buy)}, даст ${plus(near.profit)}. До него не хватает ${rub(near.buy - S.spendable)}.</p>` : ''}
      ${start ? '' : '<p>Новые лоты появляются постоянно, я пикну, когда найду.</p>'}</div>` + h;
  } else if (!all.length && !small.length) {
    h = (known ? '' : h) + (flt ? `<div class="empty"><h2>По фильтру пусто</h2><p><button class="link" data-act="clear">Сбросить фильтр</button></p></div>`
      : liq ? `<div class="empty"><h2>${S.config.off.includes('art') ? 'Артефакты выключены' : left ? 'Ищу выгодные лоты' : 'Сейчас выгодных нет'}</h2><p>${S.config.off.includes('art') ? 'Включить их можно в настройках, раздел «Где искать».' : `Смотрю ${num(S.config.liquid)} ${plural(S.config.liquid, 'артефакт', 'артефакта', 'артефактов')}, которые хорошо берут. ${left} Появится лот с прибылью от ${dec(S.config.artPercent, 1)}%, сразу будет здесь.`}</p></div>`
      : `<div class="empty"><h2>Ищу выгодные лоты</h2><p>Проверил ${num(S.scanned)} из ${num(S.total)} предметов. ${left || 'Первые находки обычно появляются за пару минут.'}</p></div>`);
  }
  if (small.length) {
    const open = showSmall || (!plan.length && !can.length && !fat.length);
    h += `<div class="group"><h2>Прибыль поменьше</h2><p>Меньше ${rub(S.minProfitNow)} с лота, но в процентах хорошо. Порог можно поменять в настройках.</p></div>` +
      (open ? small.map(row).join('') : `<div class="more"><button class="btn sec" data-act="small">Показать ${small.length}</button></div>`);
  }
  if (S.blurry) h = blurryHTML() + h;
  putList(h, fat[0] || plan[0] || can[0] || small[0] || far[0]);
}
// Артефакты, которые выгодно купить, заточить и продать.
function paintSharp(all) {
  const can = all.filter(d => d.afford), far = all.filter(d => !d.afford), to = S.config.sharpTo;
  let h = '';
  if (can.length) h += `<div class="group"><h2>Купи, заточи и продай</h2><p>Прибыль уже без комиссии${S.config.sharpCost ? ' и заточки за ' + rub(S.config.sharpCost) : ''}. ${S.config.sharpCost ? '' : 'Заточку считаю бесплатной, впиши её цену выше, если это не так.'}</p></div>` + can.map(row).join('');
  if (far.length) h += `<div class="group"><h2>Пока не потянуть</h2></div>` + far.slice(0, 60).map(row).join('');
  if (!all.length) h = `<div class="empty"><h2>${F.q ? 'По поиску пусто' : 'Пока не вижу, что выгодно точить'}</h2><p>${S.config.off.includes('art') ? 'Артефакты выключены в настройках, раздел «Где искать».' : `Сравниваю артефакты без заточки с такими же на +${to}. На первый обход уходит минут десять: у каждого надо прочитать продажи за две недели.`}</p></div>`;
  putList(h, can[0] || far[0]);
}
function putList(h, best) {
  const list = $('#list');
  if (list.dataset.h !== h) {
    const f = document.activeElement, k = list.contains(f) ? f.dataset.key : null;
    list.innerHTML = h; list.dataset.h = h;
    if (k) { const b = [...list.querySelectorAll('.row')].find(x => x.dataset.key === k); if (b) b.focus({ preventScroll: true }); }
  }
  // Пока человек сам не выбрал лот, показываем чек лучшего. Но не подменяем его под курсором.
  const lost = !picked();
  if (lost || (!chosen && innerWidth > 900 && !$('#side').matches(':hover'))) {
    chosen = false;
    if (innerWidth > 900) sel = (best || {}).key || null; else sel = null;
    list.querySelectorAll('.row').forEach(r => r.setAttribute('aria-pressed', r.dataset.key === sel));
  }
  paintCheck();
}
// Подсказка, что выбрать в поиске на аукционе в самой игре.
let copied = '';
function findBox(d) {
  const it = byId[d.id] || {}, chips = [];
  if (graded(d.id) && d.q >= 0) chips.push(`<b class="chip rk-${QRANK[d.q]}">${QUAL[d.q][0].toUpperCase() + QUAL[d.q].slice(1)}</b>`);
  if (d.p > 0) chips.push(`<b class="chip">+${d.p}</b>`);
  const title = titleOf(d), name = title.split(' ').concat(title).includes(copied) ? copied === title ? 'Название уже скопировано.' : `Скопировал «${esc(copied)}».` : '';
  if (d.name) return `<div class="find"><p>${name} ${name ? 'Вставь его в поиск и' : 'В поиске на аукционе'} выбери:</p><div>${chips.join('')}</div><p>Не находит целиком? Ищи по одному слову:</p><div>${title.split(' ').map(w => `<button class="chip" data-word="${esc(w)}">${esc(w)}</button>`).join('')}</div></div>`;
  if (!chips.length) return name ? `<div class="find"><p>${name} Вставь его в поиск на аукционе и поставь сначала дешёвые.</p></div>` : '';
  return `<div class="find"><p>${name} ${name ? 'Вставь его в поиск и' : 'В поиске на аукционе'} выбери:</p><div>${chips.join('')}</div></div>`;
}
async function autoCopy(d) {
  if (!S.config.copy) return;
  try { await navigator.clipboard.writeText(titleOf(d)); copied = titleOf(d); paintCheck(); } catch (e) { /* останется кнопка */ }
}
function paintCheck() {
  const side = $('#side'), d = picked();
  let h = '';
  if (d) {
    const many = d.amount > 1, w = S.wallet;
    const fav = S.favs.some(f => f.id === d.id);
    const why = [];
    if (d.to) {
      why.push(`За две недели на +${d.to} видел ${d.sales} ${plural(d.sales, 'продажу', 'продажи', 'продаж')}. Цену беру чуть ниже средней: у заточенных она зависит ещё и от доп. свойств.`);
      if (d.ahead) why.push(`Таких же на +${d.to} дешевле твоего сейчас ${d.ahead}.`);
    } else if (d.capped) why.push(`Обычно уходит по ${rub(d.median)}, но сейчас другие продают дешевле, поэтому цену считаю ниже.`);
    else if (d.sellUnit < d.median * .985) why.push(`За последние дни уходило по ${rub(d.median)}, но цена проседает, беру нижнюю.`);
    if (!d.to) why.push(`Оценка по ${d.sales} ${plural(d.sales, 'продаже', 'продажам', 'продажам')}, в день уходит примерно ${d.perDay >= 1.5 ? num(d.perDay) : dec(d.perDay, 1)}.${d.ahead ? ` Перед тобой в очереди ${d.ahead} ${plural(d.ahead, 'лот', 'лота', 'лотов')} дешевле.` : ''}`);
    if (d.rough) why.unshift('<span class="warn">Точно таких продаж мало или их давно не было, оценка грубая.</span>');
    if (d.name) why.push('Цену беру по модулям того же качества с таким же последним словом. Первые два слова её тоже меняют, поэтому сначала сравни в игре.');
    else if (d.bonus) why.push('У предмета есть доп. свойства, глянь их в игре перед покупкой.');
    why.push('Новые лоты аукцион показывает мне только через 10 минут, поэтому сначала глянь в игре, нет ли дешевле.');
    h = `<div class="check"><div class="head">${slot(d.id, d.q)}<div><h2>${esc(titleOf(d))}</h2><p>${esc(subOf(d))}${subOf(d) ? ', ' : ''}лот ещё ${left(d.ends)}</p></div></div>
      ${findBox(d)}
      <div class="ln"><span>Купить</span><i></i><b>${rub(d.buy)}</b></div>
      ${many ? `<div class="ln small"><span>за штуку</span><i></i><b>${rub(d.buy / d.amount)}</b></div>` : ''}
      ${d.to ? `<div class="ln"><span>Заточить до +${d.to}</span><i></i><b>${d.cost ? '−' + rub(d.cost) : 'бесплатно'}</b></div>` : ''}
      <div class="ln"><span>Выставить${d.to ? ' на +' + d.to : ''} за</span><i></i><b>${rub(d.sellTotal)}</b></div>
      ${many ? `<div class="ln small"><span>за штуку</span><i></i><b>${rub(d.sellUnit)}</b></div>` : ''}
      <div class="ln"><span>Комиссия ${dec(S.config.fee, 1)}%</span><i></i><b>−${rub(d.fee)}</b></div>
      <div class="total"><span>Чистыми</span><b>${plus(d.profit)}</b></div>
      <div class="pct">${pct(d.percent)} сверху, ${d.hours < 1 ? 'уйдёт меньше чем за час' : 'уйдёт примерно за ' + dur(d.hours).replace('~', '')}</div>
      <ul class="why">${why.map(x => `<li>${x}</li>`).join('')}
      ${w.known ? d.buy <= w.balance ? `<li>После покупки в кармане останется ${rub(w.balance - d.buy)}.</li>` : `<li class="warn">Не хватает ${rub(d.buy - w.balance)}.</li>` : ''}</ul>
      ${listed() ? '' : '<p class="gone">В списке этого лота уже нет. Если его купил ты, жми «Купил», и он попадёт в покупки.</p>'}
      <div class="go"><button class="btn" data-act="buy">Купил</button><button class="btn sec" data-act="copy">Скопировать имя</button></div>
      <div class="links"><button class="link" data-act="chart">График цены</button>${fav ? '' : '<button class="link" data-act="fav">Следить</button>'}<button class="link" data-act="hide">Скрыть лот</button><button class="link" data-act="ban">Не показывать этот предмет</button><button class="link close" data-act="close">Закрыть</button></div></div>`;
  }
  side.classList.toggle('open', !!d);
  if (side.dataset.h !== h) { const y = side.scrollTop; side.innerHTML = h; side.dataset.h = h; side.scrollTop = y; }
}

// ---------- слежу, покупки ----------
function paintPage() {
  main.dataset.v = view;
  const old = main.firstElementChild, y = old && old.dataset.p === view ? old.scrollTop : 0;
  main.innerHTML = `<div class="page scroll" data-p="${view}">${{ farm: farmHTML, builds: buildsHTML, cases: casesHTML, patches: patchesHTML, watch: watchHTML, worth: worthHTML, stock: stockHTML, setup: setupHTML }[view]()}</div>`;
  main.firstElementChild.scrollTop = y;
  if ($('#pick')) bindPick();
  if (view === 'stock' && S.wallet.capital.length > 1) capitalChart();
  if (view === 'setup') paintLimits();
}
// Всё, что можно нафармить и налутать: сначала то, что подорожало сильнее.
let farmSort = 'up';
function farmHTML() {
  const c = S.config;
  if (!c.farmOn) return '<h1>Фарм</h1><p class="lead">Здесь видно, что сейчас выгодно фармить и какой хлам из тайников подорожал.</p><button class="btn" data-act="farmon">Начать следить за ценами</button>';
  const rows = list => list.slice().sort((a, b) => farmSort === 'up' ? b.percent - a.percent : b.now - a.now).map(f => {
    const hot = f.percent >= c.farmPercent, d = Math.abs(f.percent) < 1 ? '<span class="dim">как обычно</span>' : `<span class="${f.percent > 0 ? 'up' : 'down'}">${f.percent > 0 ? '+' : '−'}${pct(Math.abs(f.percent))}</span>`;
    return `<tr data-farm-id="${esc(f.id)}"><td><div class="who">${slot(f.id, -1)}<div><button class="name" data-act="openfarm">${esc(nameOf(f.id))}</button>${hot ? '<div class="hit">Сейчас выгодно</div>' : ''}</div></div></td><td><b>${rub(f.now)}</b></td><td>${rub(f.usual)}</td><td>${d}</td><td>${f.perDay >= 1.5 ? '~' + num(f.perDay) : 'меньше двух'}</td></tr>`;
  }).join('');
  const table = (list, all) => {
    const wait = all.filter(id => !list.some(f => f.id === id));
    return (list.length ? `<div class="wide-t"><table class="farm-t"><thead><tr><th>Предмет</th><th>Берут сейчас<br>за штуку</th><th>Обычная цена</th><th>Разница</th><th>Лотов уходит<br>в день</th></tr></thead><tbody>${rows(list)}</tbody></table></div>` : '')
      + (wait.length ? `<p class="dim">${list.length ? 'Ещё считаю' : 'Считаю обычные цены, это займёт несколько минут'}: ${wait.slice(0, 6).map(id => esc(nameOf(id))).join(', ')}${wait.length > 6 ? ` и ещё ${wait.length - 6}` : ''}.</p>` : '');
  };
  const mid = med(S.stash.map(f => f.percent)), n = S.stash.length;
  const word = n < 8 ? '' : mid >= c.farmPercent ? `<p class="hit">Сейчас самое время бегать тайники: хлам берут в среднем на${nb}${pct(mid)} дороже обычного.</p>` : `<p class="dim">Тайники сейчас ${mid > 1 ? `чуть выгоднее обычного, в среднем +${pct(mid)}` : mid < -1 ? `дешевле обычного, в среднем −${pct(-mid)}` : 'стоят как обычно'}.</p>`;
  return `<h1>Фарм</h1><p class="lead">Что сейчас выгодно фармить и лутать. Обычная цена это средняя за прошлые дни, с ней и сравниваю.</p>
    <div class="seg" role="group" aria-label="Порядок"><button data-fsort="up" aria-pressed="${farmSort === 'up'}">Сильнее подорожало</button><button data-fsort="cost" aria-pressed="${farmSort === 'cost'}">Дороже стоит</button></div>
    <section><h2>Бартер</h2>${table(S.farmAll, c.farmList)}</section>
    <section><h2>Тайники</h2>${word}${table(S.stash, c.stashList)}</section>`;
}
// Вещи из кейсов: где цена сейчас между низом и верхом за последние месяцы.
const CASEW = { buy: ['up', 'Сейчас дёшево, можно брать'], sell: ['hit', 'Сейчас на верху, продавай'], wait: ['dim', 'Дёшево, но ещё падает'], flat: ['dim', 'Стоит ровно'], few: ['dim', 'Мало продаж'], '': ['dim', 'Посередине'] };
function spark(ps) {
  if (ps.length < 2) return '';
  const W = 150, H = 40, v = ps.map(p => p.v), lo = Math.min(...v), hi = Math.max(...v), t0 = ps[0].t, t1 = ps[ps.length - 1].t;
  const xy = ps.map(p => [3 + (p.t - t0) / (t1 - t0) * (W - 8), 4 + (hi - p.v) / (hi - lo || 1) * (H - 8)].map(n => n.toFixed(1)).join(' '));
  return `<svg class="spark" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" role="img" aria-label="Цена за ${Math.round((t1 - t0) / 864e5)} дней"><path d="M${xy.join('L')}" fill="none" stroke="var(--cash)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/><circle cx="${xy[xy.length - 1].split(' ')[0]}" cy="${xy[xy.length - 1].split(' ')[1]}" r="3.5" fill="var(--cash)"/></svg>`;
}
function casesHTML() {
  const day = t => { const s = new Date(t).toLocaleDateString('ru', { day: 'numeric', month: 'long', timeZone: 'UTC' }); return (s.startsWith('2 ') ? 'со ' : 'с ') + s; }, known = S.cases.filter(c => c.now || c.points.length), wait = S.cases.filter(c => !c.read && !known.includes(c)).length, none = S.cases.filter(c => c.read && !known.includes(c));
  const rows = known.map(c => {
    const [cls, word] = CASEW[c.verdict] || CASEW[''], ok = c.high > c.low && c.verdict !== 'few';
    return `<tr data-farm-id="${esc(c.id)}"><td><div class="who">${slot(c.id, -1)}<div><button class="name" data-act="openfarm">${esc(nameOf(c.id))}</button><div class="sub">${c.in ? 'Сейчас' : 'Был'} в ${{ 'Особый': 'Особом', 'Передовой': 'Передовом' }[c.case]} кейсе ${day(c.from)}</div></div></div></td>
      <td><span class="${cls}">${word}</span></td><td><b>${c.now ? rub(c.now) : ''}</b>${ok && Math.abs(c.trend) >= 2 ? `<div class="sub dim">за неделю ${c.trend > 0 ? '+' : '−'}${pct(Math.abs(c.trend))}</div>` : ''}</td>
      <td>${ok ? `<div class="range" role="img" aria-label="От ${rub(c.low)} до ${rub(c.high)}"><i style="left:${(c.pos * 100).toFixed(1)}%"></i></div><div class="ends"><span>${brief(c.low)}</span><span>${brief(c.high)}</span></div>` : ''}</td>
      <td>${ok ? spark(c.points) : ''}</td><td>${ok ? c.gain > 0 ? `<span class="up">${plus(c.gain)}</span>` : '<span class="dim">не выйдет</span>' : ''}</td></tr>`;
  }).join('');
  return `<h1>Кейсы</h1><p class="lead">Вещи из Особого и Передового кейсов. Пока вещь лежит в кейсе, её много и она дешевеет, а когда кейс меняют, она обычно дорожает. Смотрю цену за последние месяцы: бери внизу, продавай наверху.</p>
    ${rows ? `<div class="wide-t"><table class="cases"><thead><tr><th>Предмет</th><th></th><th>Берут сейчас</th><th>Низ и верх</th><th>Как менялась</th><th>Купить сейчас,<br>продать на верху</th></tr></thead><tbody>${rows}</tbody></table></div>` : ''}
    ${wait ? `<p class="dim">${rows ? 'Ещё читаю историю' : 'Читаю историю цен, это займёт несколько минут'}: ${wait} ${plural(wait, 'вещь', 'вещи', 'вещей')}.</p>` : ''}
    ${none.length ? `<p class="dim">На аукционе этого пока не видел: ${none.map(c => esc(nameOf(c.id))).join(', ')}.</p>` : ''}
    ${S.noCase.length ? `<p class="dim">Пока не могу следить: ${S.noCase.map(esc).join(', ')}. В официальной базе предметов этого ещё нет.</p>` : ''}
    <p class="dim">Прошлые взлёты не обещают новых: состав кейса выбирают разработчики.</p>`;
}
// ---------- патчноуты ----------
let patches = null, patchesAt = 0;
const noteOpen = {}; // какие патчноуты раскрыл человек: страница часто рисуется заново
main.addEventListener('toggle', e => { const d = e.target.dataset; if (d && d.note) noteOpen[d.note] = e.target.open; }, true);
async function loadPatches() {
  patchesAt = Date.now();
  try {
    const r = await fetch('/api/patches');
    if (r.ok) { patches = await r.json(); if (view === 'patches' && !itemView) paintPage(); }
  } catch (e) { patchesAt = 0; }
}
const PATCHW = {
  case: ['Положили в кейс', 'положили в кейс'], gone: ['Убрали из Особого кейса', 'убрали из кейса'], up: ['Усилили', 'усилили'],
  down: ['Ослабили', 'ослабили'], mix: ['Поменяли', 'и усилили, и ослабили'], talk: ['Упомянули', ''],
};
function lessonHTML(k, n) {
  const l = patches.lessons[k], sign = v => (v < 0 ? '−' : '+') + pct(Math.abs(v));
  if (k === 'talk') return '';
  if (!l || l.n < patches.min) return `<p class="dim">Что бывает с ценой после такого, пока не знаю: нужна история хотя бы по ${patches.min} похожим случаям${l ? `, а есть ${l.n}` : ''}. Она копится сама.</p>`;
  const w = Math.abs(l.mid) < 3 ? 'почти не меняется' : l.mid > 0 ? `<span class="up">дорожает на ${pct(l.mid)}</span>` : `<span class="down">дешевеет на ${pct(-l.mid)}</span>`;
  return `<p>Раньше после такого вещь через неделю обычно ${w}. <span class="dim">Половина из ${l.n} ${plural(l.n, 'случая', 'случаев', 'случаев')} уложилась между ${sign(l.low)} и ${sign(l.high)}.</span></p>`;
}
function patchesHTML() {
  if (Date.now() - patchesAt > 60000) loadPatches();
  const top = '<h1>Патчноуты</h1><p class="lead">Сам читаю новости игры и ищу в них вещи с аукциона. Будущую цену я не знаю, но помню, что бывало в похожих случаях раньше.</p>';
  if (!patches || !patches.notes.length) return top + '<p class="dim">Читаю патчноуты, загляни через минуту.</p>';
  const date = (d, o) => new Date(d + 'T12:00:00').toLocaleDateString('ru', { day: 'numeric', month: 'long', ...o });
  return top + patches.notes.map((n, i) => {
    const by = {}; n.items.forEach(x => (by[x.kind] = by[x.kind] || []).push(x));
    const body = Object.keys(PATCHW).filter(k => by[k]).map(k => {
      const rows = by[k].slice(0, 40).map(x => {
        const d = x.before && x.after ? (x.after / x.before - 1) * 100 : null;
        return `<tr data-farm-id="${esc(x.id)}"><td><div class="who">${slot(x.id, -1)}<div><button class="name" data-act="openfarm">${esc(nameOf(x.id))}</button>${x.line ? `<div class="sub">${esc(x.line)}</div>` : ''}</div></div></td><td>${x.before ? rub(Math.round(x.before)) : ''}</td><td>${x.after ? `<b>${rub(Math.round(x.after))}</b>` : ''}</td><td>${d === null ? '<span class="dim">мало продаж</span>' : Math.abs(d) < 2 ? '<span class="dim">так же</span>' : `<span class="${d > 0 ? 'up' : 'down'}">${d > 0 ? '+' : '−'}${pct(Math.abs(d))}</span>`}</td></tr>`;
      }).join('');
      return `<h3>${PATCHW[k][0]}</h3>${lessonHTML(k)}<div class="wide-t"><table class="patch"><thead><tr><th>Предмет</th><th>До патча</th><th>${n.fresh ? 'Сейчас' : 'Через неделю'}</th><th>Разница</th></tr></thead><tbody>${rows}</tbody></table></div>`;
    }).join('');
    return `<details class="note" data-note="${esc(n.date)}"${(noteOpen[n.date] ?? i === 0) ? ' open' : ''}><summary><b>${upper(date(n.date))}</b> <span class="dim">${n.items.length ? `${n.items.length} ${plural(n.items.length, 'предмет', 'предмета', 'предметов')} с аукциона` : 'изменений у вещей с аукциона не нашёл'}</span></summary><p><a href="${esc(n.url)}" target="_blank" rel="noopener noreferrer">Читать целиком в Steam</a></p>${body}</details>`;
  }).join('');
}
// Ликвид: как «Сделки», только на артефакты, которые ставят в сборки.
function paintLiquid() {
  if (main.dataset.v !== 'liquid') {
    main.dataset.v = 'liquid';
    main.innerHTML = `<div class="deals"><div class="filters"><input class="in" type="search" id="aq" placeholder="Найти артефакт" aria-label="Найти артефакт" autocomplete="off"><select class="in" id="fsort" aria-label="Порядок">${SORTS}</select><div class="rkw"><label for="ap">Прибыль от</label><input class="in" id="ap" data-n="artPercent" inputmode="decimal"><span>%</span></div></div>
      <div class="cols"><span></span><span>Лот</span><span>Купить</span><span>Продать</span><span>Прибыль</span><span>Уйдёт за</span></div>
      <div class="list scroll" id="list"></div></div>
      <aside class="side scroll" id="side" aria-label="Расчёт"></aside>`;
    $('#aq').value = F.aq; $('#aq').oninput = e => { F.aq = e.target.value; paintLiquid(); };
    $('#fsort').value = F.sort; $('#fsort').onchange = e => { F.sort = e.target.value; paintLiquid(); };
  }
  if (document.activeElement !== $('#ap')) $('#ap').value = dec(S.config.artPercent, 1);
  putDeals(filtered(), []);
}
function watchHTML() {
  const rows = S.favs.map(f => {
    const it = byId[f.id] || {}, art = it.c === 'art';
    return `<tr data-id="${esc(f.id)}"><td><div class="who">${slot(f.id, f.q)}<div><button class="name" data-act="open">${esc(it.n || f.id)}</button><div class="sub">${f.scanned ? f.perDay ? `в день уходит ~${f.perDay >= 1.5 ? num(f.perDay) : dec(f.perDay, 1)}` : 'продаж за эти дни не было' : 'ещё не проверил'}</div>${(f.levels || []).length > 1 ? `<div class="lvls">${f.levels.map(l => `<span>+${l.p} <b>${brief(l.live)}</b></span>`).join('')}</div>` : ''}</div></div></td>
      <td>${art ? `<select class="in" data-f="q" aria-label="Качество"><option value="-1">любое качество</option>${QUAL.map((q, i) => `<option value="${i}"${f.q === i ? ' selected' : ''}>${q}</option>`).join('')}</select>` : ''}${POINTED.includes(it.c) ? `<select class="in" data-f="p" aria-label="Заточка"><option value="-1">любая заточка</option>${Array.from({ length: 16 }, (_, i) => `<option value="${i}"${f.p === i ? ' selected' : ''}>+${i}</option>`).join('')}</select>` : ''}</td>
      <td class="${f.hitUp ? 'hit' : ''}">${f.live ? rub(f.live) : f.scanned ? '<span class="dim">мало продаж</span>' : ''}</td>
      <td>${f.market ? rub(f.market) : ''}</td>
      <td>${Math.abs(f.change) >= .5 ? `<span class="${f.change > 0 ? 'up' : 'down'}">${f.change > 0 ? '+' : '−'}${pct(Math.abs(f.change))}</span>` : f.market ? '<span class="dim">ровно</span>' : ''}</td>
      <td class="${f.hit ? 'hit' : ''}">${f.cheapest ? rub(f.cheapest) + (f.cheapN > 1 ? `<div class="sub dim">в лоте ${num(f.cheapN)} шт.</div>` : '') : f.scanned ? '<span class="dim">лотов нет</span>' : ''}</td>
      <td><input class="in" data-f="below" aria-label="Сообщить, если дешевле" placeholder="цена" value="${f.below ? num(f.below) : ''}"></td>
      <td><input class="in" data-f="above" aria-label="Сообщить, если дороже" placeholder="цена" value="${f.above ? num(f.above) : ''}"></td>
      <td><button class="link" data-act="unfav">Убрать</button></td></tr>`;
  }).join('');
  return `<h1>Слежу</h1><p class="lead">Эти предметы проверяю раз в минуту. Впиши цену за штуку, и я сообщу, когда появится лот дешевле или когда начнут брать дороже. Если вещь уже у тебя, добавь её в «Покупки»: там я слежу за взлётом сам.</p>
    <div class="pick"><input class="in" id="pick" type="search" placeholder="Добавить предмет: начни писать название" aria-label="Добавить предмет" autocomplete="off"><div class="drop scroll" id="drop" hidden></div></div>
    ${rows ? `<div class="wide-t"><table><thead><tr><th>Предмет</th><th></th><th>Берут сейчас<br>за штуку</th><th>Обычная цена</th><th>За сутки</th><th>Дешевле всего<br>сейчас, за штуку</th><th>Сообщить,<br>если дешевле</th><th>Сообщить,<br>если дороже</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>` : '<p class="dim">Пока пусто. Найди предмет в строке выше.</p>'}`;
}
function bindPick() {
  const p = $('#pick'), d = $('#drop');
  const show = () => {
    const q = p.value.trim().toLowerCase().replace(/ё/g, 'е');
    if (q.length < 2) { d.hidden = true; return; }
    const hits = items.filter(i => i.l.includes(q)).sort((a, b) => (b.l.startsWith(q) - a.l.startsWith(q)) || a.n.length - b.n.length).slice(0, 30);
    d.innerHTML = hits.map(i => `<button data-add="${esc(i.id)}">${slot(i.id, -1)}<span>${esc(i.n)}<br><span class="dim">${CATS[i.c]}</span></span></button>`).join('') || '<p style="padding:12px">Такого предмета нет</p>';
    d.hidden = false;
  };
  p.oninput = show;
  p.onkeydown = e => { if (e.key === 'Escape') { p.value = ''; show(); } if (e.key === 'ArrowDown' && !d.hidden) { e.preventDefault(); const b = d.querySelector('button'); if (b) b.focus(); } };
  d.onkeydown = e => {
    const n = { ArrowDown: 'nextElementSibling', ArrowUp: 'previousElementSibling' }[e.key];
    if (n) { e.preventDefault(); (document.activeElement[n] || p).focus(); }
  };
}
// ---------- сборки ----------
const LOOKING = 'Ищу артефакты';
const GOALS = { speed: 'Скорость', fat: 'Жир', combo: 'Комбо' };
let gear = null, buildTab = 0;
async function loadGear() {
  gear = {};
  try { gear = await (await fetch('/stats.json')).json(); } catch (e) { gear = null; return; }
  if (view === 'builds' && !itemView) paintPage();
}
const bare = id => nameOf(id).replace(/^(Контейнер|Рюкзак|Бронекостюм|Экзоброня|Комбинезон) (?=«)/, '');
const wide = x => (x > 0 ? '+' : x < 0 ? '−' : '') + dec(Math.abs(x), 1);
const untilWhen = t => { const d = new Date(t), h = d.toLocaleTimeString('ru', { hour: '2-digit', minute: '2-digit' }); return 'до ' + (d.toDateString() === new Date().toDateString() ? h : d.toLocaleDateString('ru', { day: 'numeric', month: 'long' }) + ', ' + h); };
function wishHTML() {
  const w = S.config.build, on = (a, b) => a === b ? ' selected' : '';
  const bags = Object.entries(gear.bag || {}).filter(([id]) => byId[id]).sort((a, b) => b[1].n - a[1].n || b[1].eff - a[1].eff);
  const by = [...new Set(bags.map(b => b[1].n))].map(n => `<optgroup label="${n} ${plural(n, 'место', 'места', 'мест')}">${bags.filter(b => b[1].n === n).map(([id, b]) => `<option value="${id}"${on(id, w.bag)}>${esc(bare(id))}, защита ${dec(b.prot, 1)}%</option>`).join('')}</optgroup>`).join('');
  const armor = Object.keys(gear.armor || {}).filter(id => byId[id] && gear.armor[id].own.bullet_dmg_factor).sort((a, b) => gear.armor[b].own.bullet_dmg_factor - gear.armor[a].own.bullet_dmg_factor);
  return `<form id="buildf" class="wish">
    <div class="bar"><div class="seg" role="group" aria-label="На что собирать">${Object.entries(GOALS).map(([k, v]) => `<button type="button" data-goal="${k}" aria-pressed="${w.goal === k}">${v}</button>`).join('')}</div>
      ${w.goal === 'fat' ? '' : `<div class="seg" role="group" aria-label="Брать ли изюм">${[['', 'Без изюма'], ['1', 'С изюмом']].map(([k, v]) => `<button type="button" data-raisin="${k}" aria-pressed="${w.raisin === !!k}">${v}</button>`).join('')}</div><span class="dim">Изюм выручает, когда денег мало: скорость даёт, но забирает живучесть</span>`}</div>
    <div class="fields">
      <label>Бюджет<input class="in" id="bsum" data-b="budget" inputmode="decimal" autocomplete="off" placeholder="${S.wallet.known ? 'весь карман, ' + rub(S.wallet.balance) : 'например, 5кк'}" value="${w.budget ? num(w.budget) : ''}"></label>
      <label>Контейнер<select class="in" data-b="bag"><option value="">Купить вместе со сборкой</option>${by}</select></label>
      <label>Броня<select class="in" data-b="armor"><option value="">Не указана</option>${armor.map(id => `<option value="${id}"${on(id, w.armor)}>${esc(bare(id))}</option>`).join('')}</select></label>
      ${w.armor ? `<label>Заточка брони<select class="in" data-b="up">${[0, 5, 10, 15].map(n => `<option value="${n}"${on(n, w.up)}>+${n}</option>`).join('')}</select></label>` : ''}
      <label>Ближнее оружие<select class="in" data-b="melee"><option value="0">Не считать</option>${[[7, 'красная или Кувалда'], [6, ''], [5, ''], [4, ''], [3, '']].map(([n, t]) => `<option value="${n}"${on(n, w.melee)}>+${n}% скорости${t ? ', ' + t : ''}</option>`).join('')}</select></label>
    </div>
    <label class="tick"><input type="checkbox" data-b="self"${w.self ? ' checked' : ''}><span>Заточу артефакты до +15 сам${S.config.sharpCost ? `, одна заточка стоит ${rub(S.config.sharpCost)}` : ''}</span></label>
    <button class="btn"${S.build && S.build.look ? ' disabled' : ''}>${S.build && S.build.look ? (S.build.of ? 'Ищу артефакты…' : 'Подбираю…') : 'Подобрать сборку'}</button></form>`;
}
// Лечение. Как на вики: нажал аптечку, и числа показаны с ней.
function healHTML(b, w) {
  const kits = Object.entries(gear.kit || {}).filter(([id]) => byId[id]).sort((x, y) => y[1].mend - x[1].mend);
  const id = S.config.build.kit, k = (gear.kit || {})[id] || { mend: 0, regen: 0, now: 0, time: 0 };
  const heal = .5 + .2 * (b.regen + k.regen) + (b.mend + k.mend) * (1 + b.eff / 100);
  // Под огнём регенерация впятеро слабее, а первое кровотечение забирает 30% эффективности.
  const hit = Math.max(.1 + .04 * (b.regen + k.regen) + (b.mend + k.mend) * (1 + (b.eff - 30) / 100), 0);
  const all = heal * k.time + k.now;
  const units = x => w.armor ? `<span class="dim">${num(Math.round(b.hp * x / 100))} здоровья</span>` : '';
  return `<section><h2>Лечение</h2>
    <div class="kits" role="group" aria-label="С какой аптечкой считать"><button data-kit="" aria-pressed="${!id}">Без аптечки</button>${kits.map(([i]) => `<button data-kit="${i}" aria-pressed="${i === id}"><img src="/icons/${i}.webp" alt="">${esc(nameOf(i).replace(/^Аптечка /, '').replace(/ аптечка$/, '').replace(/^./, c => c.toUpperCase()))}</button>`).join('')}</div>
    <div class="ledger"><div>В секунду<b>${dec(heal, 1)}%</b>${units(heal)}</div><div>Когда по тебе попадают<b>${dec(hit, 1)}%</b>${units(hit)}</div></div>
    <p>${id ? `${esc(nameOf(id))} действует ${k.time} секунд и ${all >= 100 ? 'успеет вылечить с нуля до полного' : `вернёт ${pct(all)} здоровья`}. ` : `Это само, без аптечки. Без артефактов было бы ${dec(b.bare, 1)}%. `}Под пулями регенерация слабеет в пять раз, а кровотечение забирает эффективность: считаю самое слабое, его вешает почти любое попадание.</p></section>`;
}
function setHTML(b, w) {
  const free = b.slots - b.items.length;
  const big = (t, v, sub) => `<div>${t}<b>${v}</b>${sub ? `<span class="dim">${sub}</span>` : ''}</div>`;
  const more = x => (x.extra || []).length ? `<div class="sub bonus">${x.extra.map(e => e.v ? `${esc(e.name)} ${e.near ? 'около ' : ''}${e.v > 0 ? '+' : '−'}${dec(Math.abs(e.v), 2)}${e.pct ? '%' : ''}` : `${esc(e.name)}, силу не знаю`).join(', ')}</div>` : '';
  const row = (id, i, q, sub, price, lot, end, x = {}) => `<tr data-build="${i}"><td><div class="who">${slot(id, q)}<div><button class="name" data-act="openbuild">${esc(nameOf(id))}</button><div class="sub">${sub}</div>${more(x)}</div></div></td>
    <td>${price ? rub(price) : '<span class="dim">твой</span>'}</td><td>${!price ? '' : lot ? untilWhen(end) : '<span class="dim">лота не вижу, цена по продажам</span>'}</td><td><button class="link" data-act="copybuild">Скопировать название</button></td></tr>`;
  const bag = (gear.bag || {})[b.bag], fat = w.goal === 'fat';
  // Из чего сложилась скорость: без этого кажется, что её всю дали артефакты.
  const walk = [['броня', b.walkBody], ['контейнер', b.walkBag], ['ближнее оружие', w.melee], ['артефакты', b.walkArt]].filter(x => Math.abs(x[1]) >= .05);
  const from = walk.length ? ` Скорость ${dec(b.walk, 1)}% это 100%, как у всех, и ещё ${walk.map(x => `${x[0]} ${wide(x[1])}%`).join(', ')}.` : '';
  const sick = b.sick.map(s => { const k = Math.min(1, s.have / Math.max(s.room, .1)); return `<div class="dose"><span>${esc(s.name)}</span><i><u style="width:${(k * 100).toFixed(1)}%"${k > .9 ? ' class="near"' : ''}></u></i><span>${s.have > .05 ? `${dec(s.have, 1)} из ${dec(s.room, 1)}` : 'погашено'}</span></div>`; }).join('');
  return `<div class="ledger">
      ${fat ? '' : big('Скорость', dec(b.walk, 1) + '%') + big('Скорость бега', dec(b.run, 1) + '%')}${big('Живучесть', dec(b.vit, 1) + '%')}${big(w.armor ? 'Пулестойкость' : 'Пулестойкость без брони', num(Math.round(b.bullet)))}
      ${w.armor ? big('Приведённое здоровье', num(b.hp)) : ''}${big('Регенерация', wide(b.regen) + '%')}${big('Эффективность лечения', wide(b.eff) + '%')}${b.mend > .005 ? big('Периодическое лечение', dec(b.mend, 1) + '%') : ''}</div>
    <p>${b.gain >= .5 ? `Пуль выдержишь на ${pct(b.gain)} больше, чем без артефактов${w.armor ? '' : ' (считал для брони на 200 пулестойкости, свою выбери выше)'}. ` : ''}${fat || walk.length > 1 ? from.trim() + ' ' : ''}Стоит <strong>${rub(b.cost)}</strong>${b.budget > b.cost ? `, останется ${rub(b.budget - b.cost)}` : ''}.${b.rough ? ' Числа со знаком «около» у неизученных артефактов: их проценты узнаешь, только когда купишь.' : ''}</p>
    <div class="wide-t"><table class="builds"><thead><tr><th>Что купить</th><th>Цена</th><th>Лот стоит</th><th></th></tr></thead><tbody>
      ${row(b.bag, -1, -1, bag ? `${b.slots} ${plural(b.slots, 'место', 'места', 'мест')}, защита ${dec(bag.prot, 1)}%, эффективность ${dec(bag.eff, 1)}%` : '', b.bagPrice, b.bagLot, b.bagEnd)}
      ${b.items.map((x, i) => row(x.id, i, x.q, `${variant(x.q, x.p)}, ${x.pct ? dec(x.pct, 1) + '%' : 'не изучен, около ' + Math.round(92.5 + 15 * x.q) + '%'}${x.low ? `, <b>понизь до ${dec(x.low, 1)}%</b>` : ''}${x.to ? `, <b>заточи до +${x.to}</b>` : ''}`, x.price, x.lot, x.end, x)).join('')}
    </tbody></table></div>
    ${b.least < 15 ? `<p class="dim after">Из одних +15 на эти деньги вышло бы заметно слабее, поэтому взял и ниже. Добавишь денег, соберу из +15.</p>` : ''}
    ${b.items.some(x => x.low) ? '<p class="dim after">Где написано «понизь», купи артефакт и понизь ему проценты в игре. Иначе заражение выйдет за порог. Ниже границы своего цвета я не опускаю.</p>' : ''}
    ${free ? `<p class="dim">${free === 1 ? 'Одно место осталось пустым' : `Пустых мест осталось ${free}`}: на эти деньги туда нечего положить без вреда.</p>` : ''}
    ${healHTML(b, w)}
    <section><h2>Заражения</h2>${sick ? `<p class="dim">Полоска до конца это порог, выше него пошёл бы урон.${b.rough ? ' Неизученные артефакты считаю по худшему.' : ''}</p><div class="doses">${sick}</div>` : '<p>Их тут нет совсем.</p>'}</section>
    ${b.extra && b.extra.length ? `<section><h2>Остальные свойства</h2><p>${b.extra.map(e => `${esc(e.name)} ${wide(e.v)}${e.pct ? '%' : ''}`).join(', ')}.</p></section>` : ''}`;
}
function huntHTML(v) {
  return `<section class="hunt"><h2>${esc(v.stage)}</h2>
    ${v.of ? `<div class="dose"><i role="progressbar" aria-label="${esc(v.stage)}" aria-valuemin="0" aria-valuemax="${v.of}" aria-valuenow="${v.done}"><u style="width:${(v.done / v.of * 100).toFixed(1)}%"></u></i><span>${v.done} из ${v.of}</span></div>` : ''}
    ${v.of && v.stage === LOOKING ? '<p class="dim">Читаю все лоты артефактов, обычно это меньше минуты. Остальной аукцион пока ждёт, потом продолжу его сам.</p>' : ''}</section>`;
}
function buildsHTML() {
  if (!gear) { loadGear(); return '<h1>Сборки</h1><p>Загружаю…</p>'; }
  const v = S.build, sets = v ? v.sets || [] : [], i = Math.min(buildTab, sets.length - 1);
  return `<h1>Сборки</h1><p class="lead">Подберу артефакты в контейнер на твои деньги и покажу, какие лоты купить. Беру только те, что люди носят, и держу заражения ниже порога, чтобы сборка не вредила.</p>
    ${wishHTML()}
    ${v && v.look ? huntHTML(v) : ''}${v && v.err ? `<p class="err">${esc(v.err)}.</p>` : ''}
    ${sets.length && !v.look ? `<section><h2>${{ speed: 'Сборка на скорость', fat: 'Сборка на жир', combo: 'Комбо: живучесть, лечение и немного скорости' }[v.wish.goal]}</h2>
      ${sets.length > 1 ? `<div class="bar"><div class="seg" role="group" aria-label="Насколько дорогая">${sets.map((s, n) => `<button data-btab="${n}" aria-pressed="${n === i}">${brief(s.cost)}</button>`).join('')}</div></div>` : ''}
      ${setHTML(sets[i], v.wish)}
      ${v.seen ? `<p class="dim after">Выбирал из ${num(v.seen)} ${plural(v.seen, 'лота', 'лотов', 'лотов')}. То, что попало в сборку, перепроверил только что.</p>` : ''}
      <p class="dim after">Дополнительные свойства с +5, +10 и +15 посчитаны, они подписаны у каждого артефакта. Где стоит «около», силу взял примерно: ни аукцион, ни база игры её не пишут. Новые лоты вижу на 10 минут позже, чем игра, поэтому перед покупкой глянь в поиске, нет ли дешевле.${v.blind ? ` Ещё не осмотрел ${v.blind} ${plural(v.blind, 'артефакт', 'артефакта', 'артефактов')}, позже может найтись сборка лучше.` : ''}</p></section>` : ''}`;
}
const wish = set => cfg({ build: { ...S.config.build, ...set } });
const askBuild = () => act(async () => { buildTab = 0; await post('build', {}); await refresh(); if (view === 'builds' && !itemView) paintPage(); });
// ---------- оценить то, что обвели на экране ----------
const WORTHC = { sell: 'hit', fall: 'hit', ok: '', wait: 'good', rise: 'good', err: 'down' };
// До какой цены ждать: обычной, а если вещь и так дорожает, то ещё на 10% выше.
const waitFor = w => w.verdict === 'rise' ? Math.round(Math.max(w.usual, w.unit * 1.1)) : w.usual;
function worthHTML() {
  const c = S.config, w = S.worth, list = w ? w.items : [], over = c.hasOverlay && c.overlay;
  const rows = list.map((d, i) => {
    const it = byId[d.id], f = S.favs.find(x => x.id === d.id), wait = d.verdict === 'wait' || d.verdict === 'rise';
    const who = it ? `${slot(d.id, d.q)}<div><button class="name" data-act="openworth">${esc(nameOf(d.id))}</button><div class="sub">${[it.c === 'art' ? variant(d.q, 0) : '', d.amount ? num(d.amount) + nb + 'шт.' : 'не разобрал, сколько штук'].filter(Boolean).join(', ')}</div>${d.also && d.also.length ? `<div class="sub">Или ${d.also.map(id => esc(nameOf(id))).join(', ')}: значок у них один</div>` : ''}</div>`
      : `<span class="slot rk-${esc(d.rank)}"><img src="data:image/png;base64,${esc(d.pic)}" alt=""></span><div><span class="name">Незнакомая вещь</span>${d.amount > 1 ? `<div class="sub">${num(d.amount)}${nb}шт.</div>` : ''}</div>`;
    const more = !wait || !d.usual ? '' : f && f.above ? `<div class="sub">Сообщу, когда будут брать от ${rub(f.above)}</div>` : '<div><button class="link" data-act="worthup">Сообщить, когда подорожает</button></div>';
    return `<tr data-w="${i}"><td><div class="who">${who}</div></td>
      <td>${d.done ? `<span class="${WORTHC[d.verdict] === undefined ? 'dim' : WORTHC[d.verdict]}">${esc(d.say)}</span>${more}` : '<span class="dim">Узнаю цену…</span>'}</td>
      <td>${d.unit ? rub(d.unit) : ''}</td><td>${d.unit ? `<b>${rub(d.total)}</b>${d.amount ? '' : '<div class="sub dim">за одну</div>'}` : ''}</td>
      <td>${d.unit ? rub(d.net) : ''}</td><td>${d.usual ? rub(d.usual) : ''}</td></tr>`;
  }).join('');
  const priced = list.filter(d => d.net > 0), sharp = list.some(d => d.unit && POINTED.includes((byId[d.id] || {}).c));
  return `<h1>Оценить</h1><p class="lead">Скажу, почём сейчас берут твои вещи и что лучше: продать или подождать.</p>
    <ol class="how">${over ? `<li>Открой в игре инвентарь и нажми <strong>${esc(c.pickKey)}</strong>. Ещё есть кнопка «Обвести вещи» в окошке поверх игры.</li><li>Экран замрёт. Обведи мышкой то, что хочешь продать.</li>` : c.hasOverlay ? '<li>Включи в «Настройках» окошко поверх игры, тогда вещи можно будет обводить прямо в ней.</li>' : ''}<li>${c.hasOverlay ? 'Или сделай' : 'Сделай'} снимок сам: Win+Shift+S, потом Ctrl+V на этой странице. <label class="link">Выбрать файл<input type="file" id="shotf" accept="image/*"></label></li></ol>
    ${w && w.look ? '<p>Смотрю, что ты обвёл…</p>' : w && w.err ? `<p class="err">${esc(w.err)}.</p>` : ''}
    ${priced.length > 1 ? `<div class="ledger"><div>Придёт за всё, если продать сейчас<b>${rub(priced.reduce((s, d) => s + d.net, 0))}</b></div></div>` : ''}
    ${rows ? `<div class="wide-t"><table class="worth"><thead><tr><th>Вещь</th><th>Совет</th><th>Выставляй<br>за штуку</th><th>За всё</th><th>Придёт<br>после комиссии</th><th>Обычная цена<br>за штуку</th></tr></thead><tbody>${rows}</tbody></table></div>
    <p class="dim">Совет считаю по продажам за две недели. Будущего я не знаю, это подсказка, а не обещание.${sharp ? ' Заточку на значке не видно, поэтому цена за незаточенную вещь.' : ''}</p>` : ''}`;
}
async function sendShot(file) {
  const pic = await createImageBitmap(file).catch(() => { throw new Error('Не смог открыть картинку'); });
  const c = document.createElement('canvas'); c.width = pic.width; c.height = pic.height; c.getContext('2d').drawImage(pic, 0, 0);
  const png = await new Promise(ok => c.toBlob(ok, 'image/png'));
  const r = await fetch('/api/worth', { method: 'POST', headers: { 'Content-Type': 'image/png' }, body: png });
  if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'Не вышло');
  await refresh();
}
// Покупка, сделанная без подсказки: что уже вписано в форму.
let own = null;
function ownHTML() {
  if (!own) return `<div class="pick"><input class="in" id="pick" type="search" placeholder="Что купил? Начни писать название" aria-label="Что купил" autocomplete="off"><div class="drop scroll" id="drop" hidden></div></div>`;
  const c = (byId[own.id] || {}).c;
  const f = (k, t, w, ph) => `<label>${t}<input class="in" data-own="${k}" style="width:${w}px" autocomplete="off" placeholder="${ph}" value="${esc(own[k] || '')}"></label>`;
  return `<form id="ownf" class="own"><div class="who">${slot(own.id, +own.q || 0)}<div><span class="name">${esc(nameOf(own.id))}</span><div class="sub"><button type="button" class="link" data-act="ownback">Другой предмет</button></div></div></div>
    ${f('price', 'Купил за', 140, 'весь лот')}${c === 'art' || c === 'weapon' || c === 'armor' ? '' : f('n', 'Штук', 80, '1')}
    ${c === 'art' ? `<label>Качество<select class="in" data-own="q">${QUAL.map((q, i) => `<option value="${i}"${+own.q === i ? ' selected' : ''}>${q}</option>`).join('')}</select></label>` : ''}
    ${c === 'art' || c === 'weapon' || c === 'armor' ? f('p', 'Заточка', 80, '0') : ''}${f('goal', 'Сообщить, когда дойдёт до', 190, 'или решу сам')}<button class="btn">Добавить</button></form>`;
}
const leftOf = p => {
  const m = (p.ends - S.now) / 6e4;
  return !p.ends ? '' : m <= 0 ? 'время вышло' : m < 60 ? `ещё ${Math.ceil(m)} мин` : m < 2880 ? `ещё ${Math.floor(m / 60)} ч` : `ещё ${Math.floor(m / 1440)} дн.`;
};
const costHTML = p => p.noCost ? `<input class="in" data-cost="${p.n}" aria-label="За сколько купил" placeholder="сколько?">` : p.buy ? rub(p.buy) : '<span class="dim">сам добыл</span>';
// Что происходит с лотом, одной строкой.
function lotState(p) {
  if (isNew(p.id)) return '<div class="sub">Этой вещи ещё нет в официальной базе, поэтому за ценой не слежу. Продашь, отметь сам.</div>';
  if (p.gone) return '<div class="hit">Пропал с аукциона, проверяю, купили ли</div>';
  if (!p.exact) return `<div class="sub">${S.now - p.listAt < 12 * 6e4 ? 'Новые лоты аукцион показывает минут через десять, жду' : 'На аукционе его пока не вижу, ищу'}</div>`;
  if (p.bid) return `<div class="hit">Есть ставка: ${rub(p.bid)}</div>`;
  if (p.told) return '<div class="hit">Цена взлетела, можно переставить дороже</div>';
  if (p.cheaper) return `<div class="down">Дешевле твоего: ${num(p.cheaper)}, самый дешёвый за ${rub(p.best * p.amount)}</div>`;
  return p.checked ? '<div class="sub">Дешевле никого нет</div>' : '';
}
// Почта: что продалось и сколько денег ждёт. Ради этого ответа и заходят в игру.
let showLots = localStorage.showLots === '1';
function mailHTML(w, lots) {
  const got = w.sold.filter(p => p.mail), lost = w.hold.filter(p => p.unsure), last = w.sold.find(p => p.auto);
  if (!got.length && !lost.length && !lots.length) return '';
  const names = l => l.map(p => esc(titleOf(p))).join(', '), gone = lots.filter(p => p.gone), seen = lots.filter(p => p.exact && !p.gone);
  const m = seen.length ? (S.now - Math.min(...seen.map(p => p.live))) / 6e4 : 0;
  const watch = !lots.length ? '' : `Слежу за ${lots.length === 1 ? 'твоим лотом' : num(lots.length) + ' твоими лотами'}, ${seen.length === lots.length ? (lots.length === 1 ? 'он' : 'все') + ' на аукционе' : `на аукционе вижу ${num(seen.length)}`}. `;
  const ago = watch + (!seen.length ? '' : m < 2 ? 'Проверял только что.' : m < 60 ? `Проверял ${Math.round(m)} мин назад.` : `Проверял ${when(S.now - m * 6e4)}.`);
  const eye = S.config.hasOverlay && S.config.overlay && S.config.readMoney && w.seen; // баланс вижу сам, кнопка почти не нужна
  const took = w.tookAt ? ` Почту ты забрал ${when(w.tookAt)}, пришло ${rub(w.took)}.` : '';
  const say = got.length ? '' : `<p>${gone.length || lost.length ? '' : `<strong>${last ? 'Новых продаж нет' : 'Пока ничего не продалось'}.</strong> `}${ago}${last ? ` Последняя: ${esc(titleOf(last))} за ${rub(last.sold)}, ${when(last.soldAt)}.` : ''}${took}</p>`;
  const rows = got.map(p => `<tr data-n="${p.n}"><td><div class="who">${slot(p.id, p.q)}<div><span class="name">${esc(titleOf(p))}</span><div class="sub">${[subOf(p), 'продано ' + when(p.soldAt)].filter(Boolean).join(', ')}</div></div></div></td><td>${rub(p.sold)}</td><td><b>${rub(p.mail)}</b></td><td class="${p.noCost ? '' : p.net >= p.buy ? 'up' : 'down'}">${p.noCost ? '' : plus(p.net - p.buy)}</td><td class="acts"><button class="link" data-act="unsell">Не продал</button></td></tr>`).join('');
  return `<section class="mail"><h2>Почта</h2><div class="ledger"><div>Сейчас на почте<b>${rub(w.mail)}</b></div>${got.length || lost.length ? `<button class="${eye && got.length ? 'link' : 'btn'}" data-act="mail">${!got.length ? 'Понял' : eye ? 'Уже забрал' : 'Забрал'}</button>` : ''}</div>${say}${got.length && eye ? '<p class="dim under">Заберёшь в игре, обнулю сам, как только увижу твой баланс в инвентаре или в планшете.</p>' : ''}
    ${gone.length ? `<p class="hit">Только что ${plural(gone.length, 'пропал', 'пропали', 'пропали')} с аукциона, проверяю, купили ли: ${names(gone)}.</p>` : ''}
    ${lost.length ? `<p>Не пойму, купили или нет: ${names(lost)}. Если сам не снимал, глянь в игре.</p>` : ''}
    ${rows ? `<div class="wide-t"><table><thead><tr><th>Что продалось</th><th>Продал за</th><th>Пришло на почту</th><th>Чистыми</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>` : ''}</section>`;
}
function stockHTML() {
  const w = S.wallet, eye = S.config.hasOverlay && S.config.overlay && S.config.readMoney && !S.demo;
  const who = (p, sub, more) => `<div class="who">${slot(p.id, p.q)}<div>${isNew(p.id) ? `<span class="name">${esc(titleOf(p))}</span>` : `<button class="name" data-act="open">${esc(titleOf(p))}</button>`}<div class="sub">${sub.filter(Boolean).join(', ')}</div>${more}</div></div>`;
  const lots = w.hold.filter(p => p.list), rest = w.hold.filter(p => !p.list);
  const onsale = lots.map(p => {
    const total = p.nowUnit * p.amount, gain = p.nowNet - p.buy;
    return `<tr data-n="${p.n}"><td>${who(p, [subOf(p), leftOf(p)], lotState(p))}</td>
      <td>${costHTML(p)}</td><td><b>${rub(p.list)}</b>${p.amount > 1 ? `<div class="sub dim">по ${rub(p.list / p.amount)}</div>` : ''}</td>
      <td>${p.checked && total ? rub(total) : `<span class="dim">${isNew(p.id) ? 'не знаю' : p.checked ? 'мало продаж' : 'узнаю…'}</span>`}</td>
      <td class="${p.noCost ? '' : gain >= 0 ? 'up' : 'down'}">${p.noCost ? `придёт ${rub(p.nowNet)}` : plus(gain)}</td>
      <td class="acts"><button class="btn sec" data-act="soldlot">Продал</button><button class="link" data-act="unlist">Снял с аукциона</button></td></tr>`;
  }).join('');
  const hold = rest.map(p => {
    const total = p.nowUnit * p.amount, gain = p.nowNet - p.buy;
    return `<tr data-n="${p.n}"><td>${who(p, [subOf(p), p.noCost ? '' : 'куплено ' + when(p.bought)], p.told ? '<div class="hit">' + (p.goal ? 'Дошло до твоей цены' : 'Цена взлетела, пора продавать') + '</div>' : '')}</td>
      <td>${costHTML(p)}</td><td><b>${total ? rub(total) : `<span class="dim">${isNew(p.id) ? 'не знаю' : 'узнаю…'}</span>`}</b>${p.amount > 1 && total ? `<div class="sub dim">по ${rub(p.nowUnit)}</div>` : ''}</td><td class="${p.noCost ? '' : gain >= 0 ? 'up' : 'down'}">${!total ? '' : p.noCost ? `придёт ${rub(p.nowNet)}` : plus(gain)}</td>
      <td><input class="in" data-goal aria-label="Сообщить, когда цена дойдёт до" placeholder="${p.tellAt ? num(p.tellAt) : 'решу сам'}" value="${p.goal ? num(p.goal) : ''}"></td>
      <td><form class="sellf" data-sell="${p.n}"><input class="in" aria-label="За сколько продал" value="${total ? num(total) : ''}"><button class="btn">Продал</button></form></td>
      <td><button class="link" data-act="unbuy">Отменить</button></td></tr>`;
  }).join('');
  const sold = w.sold.map(p => `<tr data-n="${p.n}"><td><div class="who">${slot(p.id, p.q)}<div><span class="name">${esc(titleOf(p))}</span><div class="sub">${[subOf(p), when(p.soldAt)].filter(Boolean).join(', ')}</div></div></div></td><td>${costHTML(p)}</td><td>${rub(p.sold)}</td><td>${rub(p.net)}</td><td class="${p.noCost ? '' : p.net >= p.buy ? 'up' : 'down'}">${p.noCost ? '' : plus(p.net - p.buy)}</td><td>${p.auto ? '<button class="link" data-act="unsell">Не продал</button>' : ''}</td></tr>`).join('');
  const how = S.config.lotsKnown ? `Открой в планшете «Мои лоты» на пару секунд, прочитаю сам. Не записал, тогда нажми ${esc(S.config.overlayKey)}.`
    : `Открой в планшете «Мои лоты» и нажми ${esc(S.config.overlayKey)}: прочитаю их с экрана и добавлю сюда. Дальше буду читать сам, нажимать не надо.`;
  return `<h1>Покупки</h1><p class="lead">Нажимай «Купил» в сделках, а тут отмечай, за сколько продал. Баланс сойдётся сам, комиссию вычту.</p>
    <div class="ledger">${w.known ? `<div>Всего у тебя<b>${rub(w.total)}</b></div>` : ''}<div>Лежит в товаре<b>${rub(w.invested)}</b></div>${lots.length ? `<div>Стоит на аукционе<b>${rub(lots.reduce((s, p) => s + p.list, 0))}</b></div>` : ''}<div>Заработано на перепродаже<b>${rub(w.earned)}</b></div></div>
    ${S.blurry && S.badLots ? blurryHTML() : ''}
    ${mailHTML(w, lots)}
    ${onsale ? `<section><h2>Стоит на аукционе: ${num(lots.length)} <button class="link more" data-act="lots" aria-expanded="${showLots}">${showLots ? 'Свернуть' : 'Показать'}</button></h2><p class="dim under">${showLots && lots.some(p => p.noCost) ? 'Впиши, за сколько купил, и я посчитаю прибыль. Если добыл сам, впиши 0. ' : ''}${eye ? 'Выставил ещё? ' + how + ' Без этого не узнаю, что лот твой.' : ''}</p><div class="wide-t"${showLots ? '' : ' hidden'}><table><thead><tr><th>Предмет</th><th>Купил за</th><th>Стоит за</th><th>Сейчас берут за</th><th>Чистыми</th><th></th></tr></thead><tbody>${onsale}</tbody></table></div></section>` : eye ? `<section><h2>Уже есть лоты на аукционе?</h2><p class="under">${how} Дальше сам увижу, когда их купят.</p></section>` : ''}
    <section><h2>Надо продать</h2>${hold ? '<p class="dim under">Эти вещи проверяю раз в минуту. Когда цена подскочит на 10%, скажу сам. Хочешь ждать другую цену, впиши её за весь лот.</p>' : ''}${hold ? `<div class="wide-t"><table><thead><tr><th>Предмет</th><th>Купил за</th><th>Выставляй за</th><th>Чистыми</th><th>Сообщить,<br>когда дойдёт до</th><th>За сколько продал</th><th></th></tr></thead><tbody>${hold}</tbody></table></div>` : '<p class="dim">Сейчас ничего не лежит.</p>'}</section>
    <section><h2>Купил сам, без подсказки?</h2><p class="dim under">Добавь вещь сюда, и я скажу, когда она подорожает.</p>${ownHTML()}</section>
    ${w.capital.length > 1 ? '<section><h2>Как растут деньги</h2><p class="dim">Баланс вместе с тем, что вложено в товар</p><div class="chart" id="cap"></div></section>' : ''}
    ${sold ? `<section><h2>Продано</h2><div class="wide-t"><table><thead><tr><th>Предмет</th><th>Купил за</th><th>Продал за</th><th>Пришло</th><th>Чистыми</th><th></th></tr></thead><tbody>${sold}</tbody></table></div></section>` : ''}`;
}

// ---------- настройки ----------
let keyEdit = false;
function setupHTML() {
  const c = S.config;
  const tick = (k, on, t) => `<label class="tick"><input type="checkbox" data-c="${k}"${on ? ' checked' : ''}><span>${t}</span></label>`;
  const regs = `<select class="in" id="reg" aria-label="Регион">${Object.entries(REG).map(([k, v]) => `<option value="${k}"${c.region === k ? ' selected' : ''}>${v}</option>`).join('')}</select>`;
  const key = c.hasSecret && !keyEdit
    ? `<p class="good">Ключ подключён, Client ID ${esc(c.clientId)}, регион ${REG[c.region]}.</p><div class="f"><button class="btn sec" data-act="keyedit">Поменять ключ или регион</button><button class="link" data-act="keydrop">Убрать ключ</button></div>`
    : `<ol class="steps"><li>Открой в Телеграме бота <a href="https://t.me/stalzone_api_bot" target="_blank" rel="noopener noreferrer">@stalzone_api_bot</a> и войди через аккаунт EXBO.</li><li>Отправь ему /newapp и напиши, что программа личная и смотрит цены на аукционе.</li><li>Когда заявку одобрят, бот даст две строки: Client ID и Client Secret. Вставь каждую в своё поле.</li></ol>
       <form id="keyf" class="keys">
       <label for="kid">Client ID</label><input class="in" id="kid" inputmode="numeric" spellcheck="false" autocomplete="off" placeholder="короткое число" value="${esc(c.clientId)}">
       <label for="ksec">Client Secret</label><span class="f"><input class="in wide" id="ksec" type="password" spellcheck="false" autocomplete="off" placeholder="${c.hasSecret ? 'оставь пустым, если не меняешь' : 'длинная строка из букв'}"><button type="button" class="link" data-act="keyshow">Показать</button></span>
       <label for="reg">Регион</label><div class="f">${regs}<button class="btn">Проверить и сохранить</button>${c.hasSecret ? '<button type="button" class="link" data-act="keyback">Не менять</button>' : ''}</div></form><p class="err" id="keye" hidden></p>`;
  const hook = c.hasWebhook
    ? `<p class="good">Канал подключён.</p>${tick('discordOn', c.discordOn, 'Слать выгодные лоты, которые тебе по карману')}<button class="link" data-act="hookdrop">Отключить канал</button>`
    : `<ol class="steps"><li>На своём сервере открой настройки канала, раздел «Интеграции», потом «Вебхуки».</li><li>Создай вебхук и нажми «Копировать URL вебхука».</li><li>Вставь ссылку сюда, и я пришлю проверочное сообщение.</li></ol>
       <form id="hookf" class="f"><input class="in wide" id="hookt" type="password" autocomplete="off" aria-label="Ссылка вебхука" placeholder="https://discord.com/api/webhooks/…"><button class="btn">Подключить</button></form><p class="err" id="hooke" hidden></p>`;
  return `<h1>Настройки</h1>
  <div class="set"><h2>Ключ от аукциона</h2><div class="body">${key}${S.demo ? '' : '<p id="lim"></p>'}<p class="dim">Ключ хранится только на этом компьютере. Программу можно отдать другу: ключа внутри нет.</p></div></div>
  <div class="set"><h2>Дискорд</h2><div class="body">${hook}${S.demo ? '<p class="dim">Пока включено демо, лоты в канал не отправляю: они выдуманные.</p>' : ''}</div></div>
  <div class="set"><h2>Что считать выгодным</h2><div class="body">
    <div class="f"><label for="mp">Прибыль от</label><input class="in" id="mp" data-n="minPercent" value="${dec(c.minPercent, 1)}"><span>%</span></div>
    ${tick('auto', c.auto, `Подбирать минимум в рублях под мой баланс, сейчас это ${rub(S.minProfitNow)}`)}
    ${c.auto ? '' : `<div class="f"><label for="mr">Прибыль от</label><input class="in" id="mr" data-n="minProfit" value="${num(c.minProfit)}"><span>₽</span></div>`}
    ${tick('either', c.either, 'Хватит чего-то одного: или процента, или рублей')}</div></div>
  <div class="set"><h2>Жирный лот</h2><div class="body">
    <p class="dim">Жирный это когда хорошо сразу и в процентах, и в рублях, цена точная, а продаётся вещь не дольше суток.</p>
    ${tick('fatOn', c.fatOn, 'Отдельный звук и сообщение' + (c.hasOverlay ? ' поверх игры' : ''))}
    <div class="f"><label for="fp">Прибыль от</label><input class="in" id="fp" data-n="fatPercent" value="${dec(c.fatPercent, 1)}"><span>% и сразу от</span><input class="in" aria-label="Прибыль от, рублей" data-n="fatProfit" value="${c.fatProfit ? num(c.fatProfit) : ''}" placeholder="${num(S.fatProfitNow)}"><span>₽</span></div>
    <p class="dim">${c.fatProfit ? 'Сотри рубли, и я буду подбирать их под твой баланс.' : `Рубли подбираю под твой баланс, сейчас это ${rub(S.fatProfitNow)}. Можно вписать свои.`}</p>
    <div class="f"><label for="fs">Звук</label><select class="in" id="fs" data-fs>${Object.entries(FATS).map(([k, v]) => `<option value="${k}"${c.fatSound === k ? ' selected' : ''}>${v}</option>`).join('')}</select><button class="btn sec" data-act="fatplay">Послушать</button></div>${c.sound ? '' : '<p class="err">Сейчас звук выключен. Включить можно внизу страницы.</p>'}</div></div>
  <div class="set"><h2>Что фармить</h2><div class="body">
    ${tick('farmOn', c.farmOn, 'Подсказывать, что сейчас выгодно фармить')}
    ${c.farmOn ? `<div class="f"><label for="fmp">Говорить, если дороже обычного на</label><input class="in" id="fmp" data-n="farmPercent" value="${dec(c.farmPercent, 1)}"><span>%</span></div>
    ${tick('stashOn', c.stashOn, 'Тайники: хлам и топливо для крафтеров')}
    <p class="dim">Обычная цена это средняя за прошлые дни. Для тайников смотрю на всё сразу: ${c.stashList.length} ${plural(c.stashList.length, 'вещь', 'вещи', 'вещей')}, от канистр и ткани до дрожжей.</p>
    <p class="dim">Цены всего этого видно на вкладке «Фарм». А здесь отметь бартер, о котором говорить в подсказке сверху:</p>
    <div class="cats">${c.farmList.map(id => { const f = S.farmAll.find(x => x.id === id); return `<label class="tick"><input type="checkbox" data-farm="${id}"${c.farm.includes(id) ? ' checked' : ''}><span>${esc(nameOf(id))}${f ? `<br><span class="dim">${short(f.now)}, обычно ${short(f.usual)}</span>` : ''}</span></label>`; }).join('')}</div>` : ''}</div></div>
  <div class="set"><h2>Деньги</h2><div class="body">
    <div class="f"><label for="rs">Не тратить на закупку</label><input class="in" id="rs" data-n="reserve" value="${dec(c.reserve, 1)}"><span>% баланса</span></div><p class="dim">За выставление лота игра берёт взнос, поэтому выходить в полный ноль нельзя.</p>
    <div class="f"><label for="fe">Комиссия аукциона</label><input class="in" id="fe" data-n="fee" value="${dec(c.fee, 1)}"><span>% с продажи</span></div></div></div>
  <div class="set"><h2>Как оценивать</h2><div class="body">
    <div class="f"><label for="dy">Смотреть продажи за</label><input class="in" id="dy" data-n="days" value="${dec(c.days, 0)}"><span>дней, от 1 до 14</span></div>
    <div class="f"><label for="ms">Верить цене, если продаж хотя бы</label><input class="in" id="ms" data-n="minSales" value="${c.minSales}"></div></div></div>
  <div class="set"><h2>Где искать</h2><div class="body"><p class="dim">Чем меньше категорий, тем чаще я успеваю проверять остальные.</p><div class="cats">${Object.entries(CATS).map(([k, v]) => `<label class="tick"><input type="checkbox" data-cat="${k}"${c.off.includes(k) ? '' : ' checked'}><span>${v}</span></label>`).join('')}</div>
    <p>Какое снаряжение показывать:</p>${rankChips('gearRanks', c.gearRanks, 'Какое снаряжение показывать')}
    <p>Какие артефакты показывать, по цвету качества:</p>${rankChips('artRanks', c.artRanks, 'Какие артефакты показывать')}
    ${c.banned.length ? `<p>Эти предметы не показываю. Нажми, чтобы вернуть:</p><div class="paints">${c.banned.map(id => `<button data-act="unban" data-id="${esc(id)}">${slot(id, -1)}${esc(nameOf(id))}</button>`).join('')}</div>` : ''}</div></div>
  ${c.hasOverlay ? `<div class="set"><h2>Окошко поверх игры</h2><div class="body">
    ${tick('overlay', c.overlay, 'Показывать лучшие лоты поверх Сталзоны по клавише')}
    ${c.overlay ? `<div class="f"><label for="ok">Клавиша</label><select class="in" id="ok" data-ok>${c.overlayKeys.map(k => `<option${k === c.overlayKey ? ' selected' : ''}>${k}</option>`).join('')}</select></div>${c.overlayErr ? `<p class="err">${esc(c.overlayErr)}</p>` : `<p class="dim">А ${esc(c.pickKey)} даёт обвести вещи на экране и узнать их цену.</p>`}
    ${c.overlay ? `<div class="f"><label for="oz">Размер окошка</label><select class="in" id="oz" data-oz>${[...new Set([60, 70, 80, 90, 100, 110, 120, 130, 140, 150, 160, 170, 180, 190, 200, c.overlayZoom])].sort((a, b) => a - b).map(z => `<option value="${z}"${z === c.overlayZoom ? ' selected' : ''}>${z}%</option>`).join('')}</select><span class="dim">или кнопки − и + на самом окошке</span></div>` : ''}
    ${S.blurry ? blurryHTML() : ''}
    ${c.overlay ? tick('readMoney', c.readMoney, 'Смотреть на экран игры: сколько у меня денег и какие лоты стоят') + (c.readMoney ? `<p class="dim">Первый раз открой в игре инвентарь и нажми ${esc(c.overlayKey)}, чтобы я запомнил место. Дальше баланс обновляется сам, стоит заглянуть в инвентарь. А «Мои лоты» открой в планшете и нажми ту же клавишу, они появятся в «Покупках». Я смотрю только на картинку экрана: снимки не сохраняю и никуда не отправляю. Если вещи ещё нет в базе, запоминаю её маленькую картинку, чтобы ты её узнал.</p>` : '') : ''}
    <p class="dim">Игра должна идти в окне без рамок. Окошко появляется справа наверху, а перетащить его за шапку можно куда угодно: место я запомню.${c.overlayMoved ? ' <button class="link" data-act="ovtop">Вернуть наверх</button>' : ''} Клик по лоту копирует его название. В саму игру программа не лезет.</p>` : ''}</div></div>` : ''}
  <div class="set"><h2>Как работать</h2><div class="body">
    ${tick('copy', c.copy, 'Копировать название, когда нажимаю на лот')}
    ${c.hasWindow ? tick('appWindow', c.appWindow, 'Открывать Барыча в отдельном окне, а не в браузере') + '<p class="dim">Окно работает через Edge или Chrome и ест больше памяти, чем вкладка.</p>' : ''}
    ${c.hasOverlay && c.overlay ? `<p class="dim">Вкладку можно закрыть: Барыч продолжит искать, а его значок останется у часов. Нажми на него, чтобы вернуть страницу. Чтобы выключить совсем, нажми на значок правой кнопкой.</p></div></div>` : `${tick('background', c.background, 'Искать дальше, даже если вкладка закрыта')}
    <p class="dim">${c.background ? 'Вкладку можно закрыть, чтобы браузер не ел память: лоты будут приходить в Дискорд. Открыть снова: запусти Baryga.exe. Выключить совсем: кнопка в самом низу.' : 'Сейчас программа закрывается сама через полторы минуты после вкладки.'}</p></div></div>`}
  <div class="set"><h2>Обновления</h2><div class="body"><p>Сейчас стоит версия ${esc(S.app)}.</p>${S.update.can ? `<div class="f"><button class="btn${S.update.found ? '' : ' sec'}" data-act="${S.update.found ? 'update' : 'check'}">${S.update.found ? 'Обновить до ' + esc(S.update.found) : 'Проверить обновления'}</button></div>` : ''}</div></div>
  <div class="set"><h2>Цвет стен</h2><div class="body"><div class="paints">${Object.entries(PAINTS).map(([k, [n, h]]) => `<button data-paint-set="${k}" aria-pressed="${c.paint === k}"><i style="--c:${h}"></i>${n}</button>`).join('')}</div></div></div>`;
}
// Из любого вставленного текста достаёт обе строки ключа.
function parseKey(t) {
  const parts = t.split(/[\s:=,;"']+/).filter(Boolean);
  const id = parts.find(p => /^\d{1,12}$/.test(p));
  const secret = parts.filter(p => /^[A-Za-z0-9_\-.]{20,}$/.test(p)).sort((a, b) => b.length - a.length)[0];
  return { id, secret };
}
const cfg = set => act(async () => { await post('config', { set }); await refresh(); if (view === 'setup' && !itemView) paintPage(); });

// ---------- предмет ----------
async function openItem(id, q, p) {
  itemView = { id, q, p, days: 90, data: null };
  const back = { deals: 'к сделкам', farm: 'к фарму', liquid: 'к ликвиду', cases: 'к кейсам', patches: 'к патчноутам', watch: 'к списку', stock: 'к покупкам', setup: 'к настройкам' }[view];
  main.dataset.v = 'item';
  main.innerHTML = `<div class="page scroll"><button class="link back" data-act="back">Назад ${back}</button><div class="itemhead">${slot(id, q ?? -1)}<div class="grow"><h1>${esc(nameOf(id))}</h1><p class="dim">${CATS[(byId[id] || {}).c] || ''}</p></div><button class="btn sec" data-act="copyitem">Скопировать имя</button><button class="btn sec" data-act="ownitem">Уже купил</button><button class="btn" data-act="favitem"></button></div><div id="ibody"><p class="dim">Загружаю продажи…</p></div></div>`;
  favLabel(); paint();
  const my = itemView;
  loadPast(my);
  try {
    const r = await fetch('/api/item?id=' + encodeURIComponent(id)), j = await r.json();
    if (itemView !== my) return;
    if (!r.ok) throw new Error(j.error);
    my.data = j; drawItem();
  } catch (e) { if (itemView === my) $('#ibody').innerHTML = `<p class="err">${esc(e.message)}</p><p><button class="link" data-act="reopen">Попробовать ещё раз</button></p>`; }
}
// Цены по дням за много месяцев. Прошлое Барыч дочитывает понемногу, поэтому спрашиваем ещё.
async function loadPast(my) {
  while (itemView === my) {
    try {
      const r = await fetch('/api/prices?id=' + encodeURIComponent(my.id));
      if (r.ok && itemView === my) {
        const h = await r.json(), same = my.past && my.past.sold.length === h.sold.length && my.past.left === h.left;
        my.past = h;
        if (my.data && !same) drawItem();
      }
    } catch (e) { /* спросим ещё раз */ }
    if (my.past && !my.past.left && my.past.days && Object.keys(my.past.days).length) return;
    await new Promise(ok => setTimeout(ok, 20000));
  }
}
const SPANS = [[7, 'Неделя'], [30, 'Месяц'], [90, '3 месяца'], [180, 'Полгода'], [365, 'Год']];
// Дни одной разновидности, сложенные по step штук: на годовом графике каждый день не разглядеть.
function pastLine(k, since, step) {
  const days = (itemView.past && itemView.past.days[k] || []).filter(d => d[0] >= since), out = new Map();
  days.forEach(d => { const i = Math.floor((d[0] - since) / 864e5 / step); out.has(i) ? out.get(i).push(d) : out.set(i, [d]); });
  return [...out.values()].map(l => ({ t: (l[0][0] + l[l.length - 1][0]) / 2, a: l[0][0], b: l[l.length - 1][0], v: midOf(l), n: l.reduce((s, d) => s + d[2], 0) }));
}
// Обычная цена за несколько дней: день с большим числом продаж весит больше.
function midOf(l) {
  const s = l.map(d => [d[1], Math.min(d[2], 50)]).sort((a, b) => a[0] - b[0]), half = s.reduce((n, d) => n + d[1], 0) / 2;
  let n = 0;
  for (const [v, w] of s) if ((n += w) >= half) return v;
  return 0;
}
// Что было с ценой в каждом месяце.
function monthsHTML(k) {
  const h = itemView.past;
  if (!h || !h.days[k]) return '';
  const key = t => { const d = new Date(t); return d.getFullYear() * 12 + d.getMonth(); }, by = {}, sold = {}, share = {};
  h.days[k].forEach(d => (by[key(d[0])] = by[key(d[0])] || []).push(d));
  Object.entries(h.days).forEach(([v, l]) => l.forEach(d => { const m = share[key(d[0])] = share[key(d[0])] || [0, 0]; m[1] += d[2]; if (v === k) m[0] += d[2]; }));
  h.sold.forEach(d => (sold[key(d[0])] = sold[key(d[0])] || []).push(d));
  const list = Object.keys(by).map(Number).sort((a, b) => b - a).map(m => {
    const l = by[m], s = sold[m] || [], first = new Date(Math.floor(m / 12), m % 12, 1), end = Math.min(new Date(Math.floor(m / 12), m % 12 + 1, 1), Date.now());
    const span = Math.max(1, (end - Math.max(first, h.from)) / 864e5), part = share[m] ? share[m][0] / share[m][1] : 1;
    return { m, name: upper(first.toLocaleDateString('ru', { month: 'long', year: 'numeric' }).replace(' г.', '')), v: midOf(l), n: l.reduce((x, d) => x + d[2], 0), day: s.reduce((x, d) => x + d[1], 0) / span * part, now: m === key(Date.now()) };
  }).filter(x => x.n >= 3).slice(0, 13);
  if (list.length < 2) return '';
  const top = list.reduce((a, b) => b.v > a.v ? b : a), low = list.reduce((a, b) => b.v < a.v ? b : a), wide = top.v > low.v * 1.07;
  const rows = list.map((x, i) => {
    const was = list[i + 1], d = was && was.m === x.m - 1 ? (x.v / was.v - 1) * 100 : null;
    return `<tr><td>${x.name}${x.now ? ' <span class="dim">пока</span>' : ''}</td><td><b>${rub(Math.round(x.v))}</b>${wide && x === top ? ' <span class="up">дороже всего</span>' : wide && x === low ? ' <span class="down">дешевле всего</span>' : ''}</td><td>${d === null ? '' : Math.abs(d) < 1 ? '<span class="dim">так же</span>' : `<span class="${d > 0 ? 'up' : 'down'}">${d > 0 ? '+' : '−'}${pct(Math.abs(d))}</span>`}</td><td>${x.day >= 10 ? num(x.day) : x.day >= .1 ? dec(x.day, 1) : 'почти нет'}</td></tr>`;
  }).join('');
  return `<section class="months"><h2>По месяцам</h2><div class="wide-t"><table><thead><tr><th>Месяц</th><th>Обычная цена<br>за штуку</th><th>К прошлому<br>месяцу</th><th>Продавали<br>в день</th></tr></thead><tbody>${rows}</tbody></table></div></section>`;
}
function pastNote() {
  const h = itemView.past;
  if (!h) return '';
  if (!h.from) return S.demo ? '' : '<p class="dim">Прошлые месяцы ещё не прочитаны. Займусь ими, пока эта страница открыта.</p>';
  const from = new Date(h.from).toLocaleDateString('ru', { day: 'numeric', month: 'long', year: 'numeric' }).replace(' г.', '');
  return `<p class="dim">Цены есть с ${from}${h.first ? ', раньше его не продавали' : ''}.${h.left ? h.idle ? ' Остальное дочитаю, когда закончу обход аукциона.' : ` Дочитываю прошлое, график станет точнее через ${h.wait > 90 ? num(Math.ceil(h.wait / 60)) + ' ч' : num(Math.ceil(h.wait)) + ' мин'}. Страницу можно закрыть, но с открытой быстрее.` : ''}</p>`;
}
function favLabel() { const b = main.querySelector('[data-act=favitem]'); if (b) b.textContent = S.favs.some(f => f.id === itemView.id) ? 'Не следить' : 'Следить'; }
const vkey = x => x.q + '/' + x.p;
function med(a) { if (!a.length) return 0; a = a.slice().sort((x, y) => x - y); const m = (a.length - 1) / 2; return (a[Math.floor(m)] + a[Math.ceil(m)]) / 2; }
function clean(s) { if (s.length < 4) return s; const m = med(s.map(x => x.u)); return s.filter(x => x.u >= m / 5 && x.u <= m * 5); }
const upper = t => t[0].toUpperCase() + t.slice(1);
// Почём берут каждую разновидность: медиана последних продаж. Свежих нет, тогда последняя цена из прошлого.
function priceOf(k) {
  const d = itemView.data, all = clean(d.sales.filter(s => vkey(s) === k)).sort((a, b) => b.t - a.t);
  const near = all.filter(s => s.t > Date.now() - 3 * 864e5), use = near.length >= 3 ? near : all.slice(0, 5), lots = d.lots.filter(l => vkey(l) === k);
  const low = lots.length ? Math.min(...lots.map(l => l.u)) : 0, past = !use.length && itemView.past && itemView.past.days[k] || [];
  if (past.length) {
    const old = past[past.length - 1][0], last = past.filter(x => x[0] > old - 14 * 864e5);
    return { v: Math.round(midOf(last)), n: last.reduce((n, x) => n + x[2], 0), low, old: old < Date.now() - 4 * 864e5 ? old : 0 };
  }
  return { v: use.length ? med(use.map(s => s.u)) : 0, n: all.length, low };
}
const dayName = t => new Date(t).toLocaleDateString('ru', { day: 'numeric', month: 'long' });
// Точат до +5, +10 и +15: на них свойства заметно лучше. Другие заточки в ряд не ставим,
// а если у выбранной цены почти нет, подсказываем соседние (nearText).
const SHARP = [0, 5, 10, 15];
function kinds(v) {
  const g = {}, add = (k, n) => { const [q, p] = k.split('/').map(Number); (g[k] = g[k] || { q, p, n: 0 }).n += n; };
  v.data.sales.forEach(s => add(vkey(s), 1));
  v.data.lots.forEach(s => add(vkey(s), 0));
  Object.keys(v.past ? v.past.days : {}).forEach(k => add(k, 0));
  return g;
}
// Между чем выбирать: качества и заточки. Серые артефакты видно, только если они разрешены в настройках
// или пришли прямо с такого. Открыли лот с +8, значит, и +8 будет в ряду.
function axes(v, g) {
  const l = Object.values(g), art = (byId[v.id] || {}).c === 'art' && v.id !== PROTO, has = new Set(l.map(x => x.q));
  const gray = !art || v.q === 0 || S.config.artRanks.includes('default');
  if (art) [1, 2, 3, 4, 5].forEach(q => has.add(q));
  const up = (a, b) => a - b, qs = [...has].filter(q => q || gray).sort(up);
  v.qs = qs.length ? qs : [-1];
  v.ps = art || l.some(x => x.p > 0) ? [...new Set(v.own > 0 ? [...SHARP, v.own] : SHARP)].sort(up) : [0];
}
// Таблица цен: качество по строкам, заточка по столбцам. Нажал на цену, внизу график по ней.
function priceGrid(v, g) {
  const rows = v.qs.filter(q => Object.values(g).some(x => x.q === q));
  if (Object.keys(g).length < 2 || rows.length * v.ps.length < 2) return '';
  const art = graded(v.id);
  const cell = (q, p) => {
    const k = q + '/' + p, x = priceOf(k);
    if (!x.n && !x.low) return '<td class="dim">нет</td>';
    return `<td><button class="pc" data-vk="${k}" aria-pressed="${k === v.k}"><b>${x.v ? rub(x.v) : 'от ' + rub(x.low)}</b><span>${x.old ? 'было ' + dayName(x.old) : x.n ? `${num(x.n)} ${plural(x.n, 'продажа', 'продажи', 'продаж')}` : 'ещё не продавали'}</span></button></td>`;
  };
  return `<section class="grid"><h2>Почём берут</h2><div class="wide-t"><table><thead><tr><th>${art ? 'Качество' : ''}</th>${v.ps.map(p => `<th>${v.ps.length > 1 ? '+' + p : 'Цена'}</th>`).join('')}</tr></thead><tbody>${rows.map(q => `<tr><td>${art ? `<span class="rk-t rk-${QRANK[q] || 'default'}">${upper(QUAL[q] || 'без качества')}</span>` : 'Цена'}</td>${v.ps.map(p => cell(q, p)).join('')}</tr>`).join('')}</tbody></table></div>
    <p class="dim">Нажми на цену или двигай ползунки, и график с лотами ниже будут про неё.${v.id === MODULE ? ' У модулей цена зависит ещё и от имени, поэтому это только середина.' : ''}</p></section>`;
}
// Два ползунка: редкость и заточка. Пока их тянут, сами ползунки не перерисовываем, иначе они выскочат из-под мыши.
function paintPick(v, g) {
  const box = $('#ipick'), [q, p] = v.k.split('/').map(Number), sig = v.qs + '|' + v.ps;
  const row = (axis, name, list, word) => list.length < 2 ? '' : `<div class="sl" style="--n:${list.length}"><b>${name}</b><input type="range" data-axis="${axis}" min="0" max="${list.length - 1}" step="1" aria-label="${name}"><div class="marks">${list.map((x, i) => `<button data-axis="${axis}" data-i="${i}"${axis === 'q' ? ` class="rk-${QRANK[x] || 'default'}"` : ''}>${word(x)}</button>`).join('')}</div></div>`;
  if (box.dataset.sig !== sig) {
    box.innerHTML = row('q', graded(v.id) && v.id !== MODULE ? 'Редкость' : 'Качество', v.qs, x => QUAL[x] || 'без него') + row('p', 'Заточка', v.ps, x => '+' + x);
    box.dataset.sig = sig;
  }
  box.querySelectorAll('input').forEach(el => {
    const mine = el.dataset.axis === 'q', list = mine ? v.qs : v.ps, i = list.indexOf(mine ? q : p);
    el.value = i; el.setAttribute('aria-valuetext', mine ? QUAL[q] || '' : '+' + p);
    if (mine) el.className = 'rk-' + (QRANK[q] || 'default');
    el.nextElementSibling.querySelectorAll('button').forEach((b, n) => {
      b.setAttribute('aria-pressed', n === i);
      b.classList.toggle('none', !g[mine ? list[n] + '/' + p : q + '/' + list[n]]);
    });
  });
}
function kindName(v) {
  const [q, p] = v.k.split('/').map(Number);
  return upper([QUAL[q], v.ps.length > 1 ? '+' + p : ''].filter(Boolean).join(' ') || 'без качества');
}
function slide(axis, i) {
  const v = itemView, [q, p] = v.k.split('/').map(Number);
  v.k = axis === 'q' ? v.qs[i] + '/' + p : q + '/' + v.ps[i];
  drawItem();
}
// Что известно о выбранной разновидности, одной строкой.
function kindText(v, g) {
  if (v.qs.length < 2 && v.ps.length < 2) return '';
  const x = priceOf(v.k), low = x.low ? `Сейчас самый дешёвый лот стоит ${rub(x.low)}.` : '';
  const t = x.old ? `Последний раз брали ${dayName(x.old)}, тогда по <b>${rub(x.v)}</b>.` : x.v ? `Обычно берут за <b>${rub(x.v)}</b>, вижу ${num(x.n)} ${plural(x.n, 'продажу', 'продажи', 'продаж')}.` : low ? 'Продаж ещё не видел.' : 'Таких пока не видел: ни лотов, ни продаж.';
  return `<p class="kind">${[t, low, x.n < 3 || x.old ? nearText(v, g) : ''].filter(Boolean).join(' ')}</p>`;
}
function nearText(v, g) {
  const [q, p] = v.k.split('/').map(Number);
  if (!p) return '';
  const l = Object.values(g).filter(x => x.q === q && x.p > 0 && x.p !== p && Math.abs(x.p - p) < 5).sort((a, b) => a.p - b.p);
  const out = [l.filter(x => x.p < p).pop(), l.find(x => x.p > p)].filter(Boolean).map(x => { const c = priceOf(x.q + '/' + x.p); return c.v ? `+${x.p} брали за ${rub(c.v)}` : c.low ? `+${x.p} продают от ${rub(c.low)}` : ''; }).filter(Boolean);
  return out.length ? `Рядом: ${out.join(', ')}.` : '';
}
function drawItem() {
  const v = itemView, d = v.data, g = kinds(v);
  if (!v.k && g[v.q + '/' + v.p]) { v.k = v.q + '/' + v.p; if (!SHARP.includes(v.p)) v.own = v.p; }
  axes(v, g);
  if (!v.k) {
    const best = Object.entries(g).filter(([, x]) => v.qs.includes(x.q) && v.ps.includes(x.p)).sort((a, b) => b[1].n - a[1].n)[0];
    v.k = best ? best[0] : v.qs[0] + '/' + v.ps[0];
  }
  const since = Date.now() - v.days * 864e5;
  const mine = clean(d.sales.filter(s => vkey(s) === v.k)), sales = mine.filter(s => s.t >= since);
  const lots = d.lots.filter(s => vkey(s) === v.k).sort((a, b) => a.u - b.u);
  const stack = lots.some(l => l.n > 1) || sales.some(l => l.n > 1);
  if (!$('#irest')) $('#ibody').innerHTML = '<div id="igrid"></div><div id="ipick"></div><div id="irest"></div>';
  $('#igrid').innerHTML = priceGrid(v, g);
  paintPick(v, g);
  $('#irest').innerHTML = `<div class="bar">${v.qs.length > 1 || v.ps.length > 1 ? `<h2>${kindName(v)}</h2>` : ''}<div class="seg">${SPANS.map(([n, w]) => `<button data-days="${n}" aria-pressed="${v.days === n}">${w}</button>`).join('')}</div>
    <span class="dim">${v.days > 7 ? '' : 'Точки это продажи, '}линия это обычная цена за штуку</span></div>
    ${kindText(v, g)}<div class="chart" id="ch"></div>${pastNote()}${monthsHTML(v.k)}
    <div class="two"><section><h2>Сейчас на аукционе</h2>${lots.length ? table([lots.some(l => l.name) ? 'Модуль' : '', 'За штуку', stack ? 'Штук' : '', stack ? 'Весь лот' : '', 'Осталось'], lots.slice(0, 25).map(l => [esc(l.name || ''), rub(l.u), stack ? num(l.n) : '', stack ? rub(l.buy) : '', left(l.ends)])) : '<p class="dim">Лотов с выкупом нет.</p>'}</section>
    <section><h2>Последние продажи</h2>${mine.length ? table(['За штуку', stack ? 'Штук' : '', 'Когда'], mine.slice(0, 25).map(s => [rub(s.u), stack ? num(s.n) : '', when(s.t)])) : '<p class="dim">Продаж не видно.</p>'}</section></div>`;
  const ref = lots[0] ? { v: lots[0].u, t: 'Дешевле всего сейчас ' + rub(lots[0].u) } : null, day = x => new Date(x).toLocaleDateString('ru', { day: 'numeric', month: 'long' });
  const line = pastLine(v.k, since, { 90: 2, 180: 3, 365: 6 }[v.days] || 1);
  if (line.length < 2) {
    $('#ch').innerHTML = `<p class="dim" style="padding:30px 0">${v.past ? 'За это время продаж почти не было, график не построить.' : 'Загружаю прошлые цены…'}</p>`;
    return;
  }
  chart($('#ch'), { line, dots: v.days > 7 ? [] : sales, t0: Math.min(line[0].a, ...(v.days > 7 ? [] : sales.map(s => s.t))), t1: Date.now(), ref, bands: v.past.bands,
    tip: p => `<b>${rub(Math.round(p.v))}</b>${p.a === p.b ? day(p.a) : day(p.a) + ' – ' + day(p.b)}` });
}
function table(head, rows) {
  const keep = head.map((h, i) => h !== '');
  return `<table><thead><tr>${head.filter((h, i) => keep[i]).map(h => `<th>${h}</th>`).join('')}</tr></thead><tbody>${rows.map(r => `<tr>${r.filter((c, i) => keep[i]).map(c => `<td>${c}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
}
function capitalChart() {
  const c = S.wallet.capital.map(p => ({ t: p.t, v: p.v }));
  c.push({ t: Math.max(S.now, c[c.length - 1].t + 1), v: c[c.length - 1].v });
  chart($('#cap'), { line: c, stepped: true, t0: c[0].t, t1: c[c.length - 1].t, h: 210, zero: true, tip: p => `<b>${rub(p.v)}</b>${when(p.t)}` });
}
function ticks(lo, hi, n) {
  const raw = (hi - lo) / n || 1, mag = 10 ** Math.floor(Math.log10(raw)), s = [1, 2, 2.5, 5, 10].find(k => k * mag >= raw) * mag, out = [];
  for (let v = Math.ceil(lo / s - 1e-9) * s; v <= hi + s * 1e-6; v += s) out.push(v);
  return out;
}
function chart(el, o) {
  const W = Math.max(320, el.clientWidth), H = o.h || 300, L = 74, R = 14, T = o.ref ? 24 : 12, B = 30;
  const vals = o.line.map(p => p.v).concat((o.dots || []).map(p => p.u), o.ref ? [o.ref.v] : []);
  let lo = Math.min(...vals), hi = Math.max(...vals);
  const pad = (hi - lo || hi || 1) * .08; lo = o.zero ? 0 : Math.max(0, lo - pad); hi += pad;
  const x = t => L + (t - o.t0) / (o.t1 - o.t0 || 1) * (W - L - R), y = v => T + (hi - v) / (hi - lo) * (H - T - B);
  const ys = ticks(lo, hi, 4), span = o.t1 - o.t0, nx = W < 560 ? 3 : 6;
  const lab = t => new Date(t).toLocaleString('ru', span > 200 * 864e5 ? { month: 'short', year: 'numeric' } : span < 2 * 864e5 ? { hour: '2-digit', minute: '2-digit' } : { day: 'numeric', month: 'short' });
  const xs = Array.from({ length: nx }, (_, i) => o.t0 + span * (i + .5) / nx);
  let path = '';
  o.line.forEach((p, i) => { path += i ? o.stepped ? `H${x(p.t).toFixed(1)}V${y(p.v).toFixed(1)}` : `L${x(p.t).toFixed(1)} ${y(p.v).toFixed(1)}` : `M${x(p.t).toFixed(1)} ${y(p.v).toFixed(1)}`; });
  const end = o.line[o.line.length - 1];
  const yl = v => hi >= 1e4 ? v >= 1e6 ? dec(v / 1e6, 2) + nb + 'млн' : v >= 1e3 ? dec(v / 1e3, 1) + nb + 'тыс.' : num(v) : hi < 10 ? dec(v, 1) : num(v);
  const bands = (o.bands || []).map(b => ({ ...b, a: Math.max(b.from, o.t0), z: Math.min(b.to || b.from, o.t1) })).filter(b => (b.to ? b.z > b.a : b.from > o.t0 && b.from < o.t1)).map(b => {
    const w = x(b.z) - x(b.a), name = { 'Особый': 'В Особом кейсе', 'Передовой': 'Появился в Передовом' }[b.name] || b.name;
    return (b.to ? `<rect x="${x(b.a).toFixed(1)}" y="${T}" width="${w.toFixed(1)}" height="${H - T - B}" fill="var(--text)" opacity=".1"/>` : `<line x1="${x(b.from)}" x2="${x(b.from)}" y1="${T}" y2="${H - B}" stroke="var(--dim)" stroke-dasharray="2 4"/>`) +
      (b.to && w < 112 ? '' : `<text class="band" x="${(x(b.a) + 7).toFixed(1)}" y="${H - B - 9}">${name}</text>`);
  }).join('');
  let seen = ''; const xt = xs.map(t => { const s = lab(t); if (s === seen) return ''; seen = s; return `<text x="${x(t)}" y="${H - 8}" text-anchor="middle">${s}</text>`; }).join('');
  el.innerHTML = `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="График цены">
    ${ys.map(v => `<line x1="${L}" x2="${W - R}" y1="${y(v)}" y2="${y(v)}" stroke="var(--line)"/><text x="${L - 9}" y="${y(v) + 5}" text-anchor="end">${yl(v)}</text>`).join('')}${xt}
    ${bands}${(o.dots || []).map(p => `<circle cx="${x(p.t).toFixed(1)}" cy="${y(p.u).toFixed(1)}" r="2.6" fill="var(--text)" opacity=".34"/>`).join('')}
    ${o.stepped ? `<path d="${path}V${y(lo)}H${x(o.line[0].t)}Z" fill="var(--cash)" opacity=".1"/>` : ''}
    ${o.ref ? `<line x1="${L}" x2="${W - R}" y1="${y(o.ref.v)}" y2="${y(o.ref.v)}" stroke="var(--dim)" stroke-width="1.5" stroke-dasharray="6 4"/>` : ''}
    <path d="${path}" fill="none" stroke="var(--cash)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>
    <circle cx="${x(end.t)}" cy="${y(end.v)}" r="4.5" fill="var(--cash)" stroke="var(--wall)" stroke-width="2"/>
    ${o.ref ? `<text class="ref" x="${W - R}" y="14" text-anchor="end">${o.ref.t}</text>` : ''}
    <g class="cur" style="display:none"><line y1="${T}" y2="${H - B}" stroke="var(--dim)"/><circle r="5" fill="var(--cash)" stroke="var(--wall)" stroke-width="2"/></g></svg><div class="tip"></div>`;
  const svg = el.querySelector('svg'), cur = el.querySelector('.cur'), tip = el.querySelector('.tip');
  const pts = o.stepped ? o.line.slice(0, -1) : o.line;
  svg.onpointermove = e => {
    const b = svg.getBoundingClientRect(), k = W / b.width, mx = (e.clientX - b.left) * k;
    let p = pts[0];
    if (o.stepped) { pts.forEach(q => { if (x(q.t) <= mx) p = q; }); } else pts.forEach(q => { if (Math.abs(x(q.t) - mx) < Math.abs(x(p.t) - mx)) p = q; });
    const px = o.stepped ? Math.min(Math.max(mx, x(p.t)), W - R) : x(p.t), py = y(p.v);
    cur.style.display = ''; cur.firstElementChild.setAttribute('x1', px); cur.firstElementChild.setAttribute('x2', px);
    cur.lastElementChild.setAttribute('cx', px); cur.lastElementChild.setAttribute('cy', py);
    tip.innerHTML = o.tip(p); tip.style.display = 'block';
    const half = tip.offsetWidth / 2;
    tip.style.left = Math.min(Math.max(px / k, half), b.width - half) + 'px';
    const up = py / k - 12; tip.style.top = (up < tip.offsetHeight ? py / k + tip.offsetHeight + 14 : up) + 'px';
  };
  svg.onpointerleave = () => { cur.style.display = 'none'; tip.style.display = 'none'; };
}

// ---------- нажатия ----------
async function copyName(name) {
  try { await navigator.clipboard.writeText(name); copied = name; if (listy() && !itemView) paintCheck(); toast('Скопировал: ' + name + '. Вставь в поиск аукциона'); }
  catch (e) { toast('Не вышло скопировать, набери вручную: ' + name, null, true); }
}
document.addEventListener('click', e => {
  const t = e.target.closest('button,[data-act]');
  if (!e.target.closest('.pick')) { const d = $('#drop'); if (d) d.hidden = true; }
  if (e.target.id === 'side') { sel = null; relist(); return; }
  if (!t) return;
  if (t.dataset.go) return go(t.dataset.go);
  if (t.classList.contains('row')) { sel = t.dataset.key; chosen = true; main.querySelectorAll('.row').forEach(r => r.setAttribute('aria-pressed', r === t)); paintCheck(); $('#side').scrollTop = 0; const d = picked(); if (d) autoCopy(d); return; }
  if (t.dataset.mode) { mode = t.dataset.mode; sel = null; chosen = false; main.dataset.v = ''; return paintDeals(); }
  if (t.dataset.rank) {
    const [k, r] = t.dataset.rank.split(':'), on = S.config[k];
    return cfg({ [k]: RORD.filter(x => x === r ? !on.includes(r) : on.includes(x)) });
  }
  if (t.dataset.add && view === 'stock') { own = { id: t.dataset.add }; paintPage(); return main.querySelector('[data-own=price]').focus(); }
  if (t.dataset.add) return act(async () => { await post('fav', { id: t.dataset.add, on: true, q: -1, p: -1, below: 0 }); toast('Слежу: ' + nameOf(t.dataset.add)); t.blur(); $('#pick').value = ''; await refresh(); paintPage(); });
  if (t.dataset.word) { chosen = true; kept = picked(); return copyName(t.dataset.word); }
  if (t.dataset.fsort) { farmSort = t.dataset.fsort; return paintPage(); }
  if (t.dataset.goal) return wish({ goal: t.dataset.goal }).then(() => S.build && !S.build.look ? askBuild() : paintPage());
  if (t.dataset.raisin != null) return wish({ raisin: !!t.dataset.raisin }).then(() => S.build && !S.build.look ? askBuild() : paintPage());
  if (t.dataset.kit != null) return wish({ kit: t.dataset.kit }).then(paintPage);
  if (t.dataset.btab) { buildTab = +t.dataset.btab; return paintPage(); }
  if (t.dataset.vk) { itemView.k = t.dataset.vk; return drawItem(); }
  if (t.dataset.axis) return slide(t.dataset.axis, +t.dataset.i);
  if (t.dataset.days) { itemView.days = +t.dataset.days; return drawItem(); }
  if (t.dataset.paintSet) return cfg({ paint: t.dataset.paintSet });
  const d = picked(), tr = t.closest('tr');
  const run = {
    quit: () => act(async () => { await post('quit', {}); lost = 'quit'; if (es) es.close(); banner(); clearTimeout(retry); retry = setTimeout(refresh, 2500); }),
    skip: () => { skipped = S.update.found; banner(); },
    check: () => act(async () => { t.disabled = true; try { toast(await post('check', {})); skipped = ''; await refresh(); if (view === 'setup' && !itemView) paintPage(); } finally { t.disabled = false; } }),
    update: () => act(async () => { updating = true; await post('update', {}); const w = setInterval(async () => { await refresh(); if (S.update.err) clearInterval(w); }, 500); }),
    cash: () => cashIn.focus(),
    far: () => { showFar = true; relist(); },
    small: () => { showSmall = true; paintDeals(); },
    clear: () => { if (view === 'liquid') F.aq = ''; else F.q = F.cat = ''; main.dataset.v = ''; relist(); },
    close: () => { sel = null; relist(); },
    copy: () => { chosen = true; kept = d; copyName(titleOf(d)); },
    copyitem: () => copyName(nameOf(itemView.id)),
    chart: () => openItem(d.id, d.q, d.p),
    reopen: () => openItem(itemView.id, itemView.q, itemView.p),
    fav: () => act(async () => { await post('fav', { id: d.id, on: true, q: d.q, p: d.to || d.p, below: 0 }); toast('Слежу: ' + nameOf(d.id)); refresh(); }),
    favitem: () => act(async () => { const on = !S.favs.some(f => f.id === itemView.id); const [q, p] = POINTED.includes((byId[itemView.id] || {}).c) && itemView.k ? itemView.k.split('/').map(Number) : [-1, -1]; await post('fav', { id: itemView.id, on, q, p, below: 0 }); toast(on ? 'Слежу: ' + [nameOf(itemView.id), variant(q, p)].filter(Boolean).join(' ') : 'Больше не слежу'); await refresh(); favLabel(); }),
    hide: () => act(async () => { const k = d.key; await post('hide', { key: k, on: true }); sel = null; toast('Лот скрыт', () => act(async () => { await post('hide', { key: k, on: false }); refresh(); })); refresh(); }),
    ban: () => act(async () => { const id = d.id; await post('ban', { id, on: true }); sel = null; toast('Больше не показываю: ' + nameOf(id), () => act(async () => { await post('ban', { id, on: false }); refresh(); })); refresh(); }),
    unban: () => act(async () => { await post('ban', { id: t.dataset.id, on: false }); await refresh(); paintPage(); }),
    ownitem: () => { own = { id: itemView.id, q: itemView.q, p: itemView.p > 0 ? itemView.p : '' }; go('stock'); const i = main.querySelector('[data-own=price]'); i.focus(); i.scrollIntoView({ block: 'center' }); },
    ownback: () => { own = null; paintPage(); $('#pick').focus(); },
    buy: () => act(async () => { t.disabled = true; try { const n = await post('buy', { key: d.key }); sel = null; await refresh(); toast(S.wallet.known ? 'Записал в покупки. В кармане ' + rub(S.wallet.balance) : 'Записал в покупки', () => act(async () => { await post('unbuy', { n: +n }); refresh(); })); } finally { t.disabled = false; } }),
    soldlot: () => act(async () => { const p = S.wallet.hold.find(h => h.n === +tr.dataset.n), gain = +await post('sell', { n: p.n, price: p.list }); t.blur(); await refresh(); paintPage(); toast(p.noCost ? 'Записал, продано за ' + rub(p.list) : gain >= 0 ? 'Красава, чистыми ' + plus(gain) : 'Записал, в этот раз ' + plus(gain)); }),
    unlist: () => act(async () => { await post('unlist', { n: +tr.dataset.n }); toast('Лот снят, вещь снова у тебя'); t.blur(); await refresh(); paintPage(); }),
    mail: () => act(async () => { t.disabled = true; try { const sum = S.wallet.mail; await post('mail', {}); await refresh(); paintPage(); toast(sum ? `Почта пустая, ${rub(sum)} теперь в кармане` : 'Понял, больше не спрашиваю'); } finally { t.disabled = false; } }),
    lots: () => { showLots = !showLots; localStorage.showLots = showLots ? '1' : ''; paintPage(); },
    unsell: () => act(async () => { await post('unsell', { n: +tr.dataset.n }); toast('Вернул вещь в покупки'); t.blur(); await refresh(); paintPage(); }),
    unbuy: () => act(async () => { await post('unbuy', { n: +tr.dataset.n }); toast('Покупка убрана, деньги снова в кармане'); t.blur(); await refresh(); paintPage(); }),
    open: () => { const p = tr.dataset.id ? S.favs.find(f => f.id === tr.dataset.id) : S.wallet.hold.find(h => h.n === +tr.dataset.n); openItem(p.id, p.q, p.p); },
    openbuild: () => { const b = S.build.sets[Math.min(buildTab, S.build.sets.length - 1)], x = b.items[+tr.dataset.build]; x ? openItem(x.id, x.q, x.to || x.p) : openItem(b.bag, -1, 0); },
    copybuild: () => { const b = S.build.sets[Math.min(buildTab, S.build.sets.length - 1)], x = b.items[+tr.dataset.build]; copyName(nameOf(x ? x.id : b.bag)); },
    openworth: () => { const w = S.worth.items[+tr.dataset.w]; openItem(w.id, w.q, 0); },
    worthup: () => act(async () => { const w = S.worth.items[+tr.dataset.w], f = S.favs.find(x => x.id === w.id) || { q: w.q, p: w.q >= 0 ? 0 : -1, below: 0 }, up = waitFor(w); await post('fav', { id: w.id, on: true, q: f.q, p: f.p, below: f.below, above: up }); toast('Сообщу, когда будут брать от ' + rub(up)); t.blur(); await refresh(); paintPage(); }),
    farmon: () => cfg({ farmOn: true }).then(() => { t.blur(); paintPage(); }),
    openfarm: () => openItem(t.closest('tr').dataset.farmId, -1, 0),
    unfav: () => act(async () => { await post('fav', { id: tr.dataset.id, on: false, q: -1, p: -1 }); t.blur(); await refresh(); paintPage(); }),
    back: () => { itemView = null; main.innerHTML = ''; main.dataset.v = ''; paint(); if (!listy()) paintPage(); },
    keyedit: () => { keyEdit = true; paintPage(); $('#kid').focus(); },
    ovtop: () => act(async () => { await post('config', { set: { overlayMoved: false } }); toast('Окошко снова будет справа наверху'); await refresh(); paintPage(); }),
    keyshow: () => { const i = $('#ksec'), on = i.type === 'password'; i.type = on ? 'text' : 'password'; t.textContent = on ? 'Скрыть' : 'Показать'; },
    keyback: () => { keyEdit = false; paintPage(); },
    keydrop: () => act(async () => { toast(await post('key', { region: S.config.region })); await refresh(); paintPage(); }),
    hookdrop: () => act(async () => { toast(await post('webhook', { webhook: '' })); await refresh(); paintPage(); }),
    farmhide: () => act(async () => { await post('farmhide', { on: true }); toast('Подсказку спрятал на полдня', () => act(async () => { await post('farmhide', { on: false }); refresh(); })); refresh(); }),
    fatplay: () => fatPlay($('#fs').value),
    sound: () => cfg({ sound: !S.config.sound }).then(() => S.config.sound && beep()),
    pause: () => cfg({ paused: !S.config.paused }),
  }[t.dataset.act];
  if (run) run();
});
document.addEventListener('submit', e => {
  e.preventDefault();
  const f = e.target;
  if (f.id === 'cash') return act(saveCash);
  if (f.id === 'buildf') return act(async () => {
    const t = $('#bsum').value.trim(), v = t ? parseMoney(t) : 0;
    if (v === null) throw new Error('Не понял бюджет. Напиши числом, можно коротко: 5кк или 800к');
    document.activeElement.blur(); await wish({ budget: v }); await askBuild();
  });
  if (f.dataset.sell) return act(async () => {
    const v = parseMoney(f.querySelector('input').value);
    if (!v) throw new Error('Напиши сумму числом, можно коротко: 2кк или 500к');
    const gain = +await post('sell', { n: +f.dataset.sell, price: v });
    document.activeElement.blur(); await refresh(); paintPage();
    toast(gain >= 0 ? 'Красава, чистыми ' + plus(gain) : 'Записал, в этот раз ' + plus(gain));
  });
  if (f.id === 'ownf') return act(async () => {
    const sum = k => own[k] ? parseMoney(own[k]) : 0, price = sum('price'), goal = sum('goal');
    if (!price) throw new Error('Напиши, за сколько купил, можно коротко: 2кк или 500к');
    if (goal === null) throw new Error('Не понял, до какой цены ждать. Напиши числом: 2кк или 500к');
    const id = own.id;
    await post('own', { id, price, goal, n: +own.n || 1, q: +own.q || 0, p: parseInt(String(own.p || 0).replace('+', ''), 10) || 0 });
    own = null; document.activeElement.blur(); await refresh(); paintPage();
    toast(nameOf(id) + ': слежу за ценой');
  });
  const send = async (btn, err, fn) => {
    const b = f.querySelector('.btn'), old = b.textContent; b.disabled = true; b.textContent = btn; err.hidden = true;
    try { const m = await fn(); keyEdit = false; await refresh(); paintPage(); toast(m); }
    catch (x) { err.textContent = x.message; err.hidden = false; b.disabled = false; b.textContent = old; }
  };
  if (f.id === 'keyf') return send('Проверяю…', $('#keye'), () => {
    let id = $('#kid').value.trim(), secret = $('#ksec').value.trim();
    const region = $('#reg').value;
    if (/^\d+$/.test(secret) && id.length > 15) [id, secret] = [secret, id]; // перепутал местами
    if (!id) throw new Error('Впиши Client ID, это короткое число от бота');
    if (!/^\d+$/.test(id)) throw new Error('Client ID должен быть числом. Похоже, в верхнее поле попало что-то другое');
    if (!secret && !(S.config.hasSecret && id === S.config.clientId)) throw new Error('Впиши Client Secret, это длинная строка из букв');
    return post('key', { clientId: id, secret, region });
  });
  if (f.id === 'hookf') return send('Проверяю…', $('#hooke'), () => post('webhook', { webhook: $('#hookt').value }));
});
document.addEventListener('change', e => {
  const t = e.target;
  if (t.id === 'shotf') { const f = t.files[0]; t.blur(); return f && act(() => sendShot(f)); }
  if (t.dataset.c) return cfg({ [t.dataset.c]: t.checked }).then(late);
  if ('shto' in t.dataset) return cfg({ sharpTo: +t.value });
  if (t.dataset.farm) return cfg({ farm: [...main.querySelectorAll('[data-farm]')].filter(x => x.checked).map(x => x.dataset.farm) });
  if (t.dataset.n === 'sharpCost' && !t.value.trim()) return cfg({ sharpCost: 0 });
  if ('fs' in t.dataset) { fatPlay(t.value); return cfg({ fatSound: t.value }); }
  if (t.dataset.n === 'fatProfit' && !t.value.trim()) return cfg({ fatProfit: 0 });
  if ('oz' in t.dataset) return cfg({ overlayZoom: +t.value });
  if ('ok' in t.dataset) return cfg({ overlayKey: t.value }).then(late);
  if (t.dataset.cat) return cfg({ off: [...main.querySelectorAll('[data-cat]')].filter(x => !x.checked).map(x => x.dataset.cat) });
  if (t.dataset.n) {
    const v = parseMoney(t.value.replace('%', ''));
    const f = parseFloat(t.value.replace(',', '.'));
    const val = ['minProfit', 'minSales', 'fatProfit', 'sharpCost'].includes(t.dataset.n) ? v : f;
    if (val === null || Number.isNaN(val)) { toast('Тут нужно число', null, true); t.value = t.defaultValue; t.blur(); return listy() ? relist() : paintPage(); }
    return cfg({ [t.dataset.n]: val });
  }
  if (t.dataset.own === 'q') own.q = t.value;
  if (t.dataset.b) {
    const k = t.dataset.b, v = k === 'budget' ? (t.value.trim() ? parseMoney(t.value) : 0) : k === 'self' ? t.checked : k === 'up' || k === 'melee' ? +t.value : t.value;
    if (v === null) return toast('Не понял бюджет. Напиши числом, можно коротко: 5кк или 800к', null, true);
    return wish({ [k]: v }).then(() => { if (k !== 'budget') { t.blur(); paintPage(); } });
  }
  if (t.dataset.cost) {
    const v = t.value.trim() === '0' ? 0 : parseMoney(t.value);
    if (!t.value.trim()) return;
    if (v === null) return toast('Напиши сумму числом, можно коротко: 2кк или 500к', null, true);
    return act(async () => { await post('cost', { n: +t.dataset.cost, price: v }); toast(v ? 'Записал, прибыль посчитал' : 'Записал: добыл сам, всё в плюс'); await refresh(); if (!main.contains(document.activeElement) || document.activeElement === t) { t.blur(); paintPage(); } });
  }
  if ('goal' in t.dataset) {
    const v = t.value.trim() ? parseMoney(t.value) : 0;
    if (v === null) return toast('Напиши сумму числом, можно коротко: 2кк или 500к', null, true);
    act(async () => { await post('goal', { n: +t.closest('tr').dataset.n, goal: v }); toast(v ? 'Сообщу, когда дойдёт до ' + rub(v) : 'Решу сам, когда пора'); await refresh(); if (!main.contains(document.activeElement) || document.activeElement === t) { t.blur(); paintPage(); } });
  }
  if (t.dataset.f) {
    const id = t.closest('tr').dataset.id, tr = t.closest('tr'), q = tr.querySelector('[data-f=q]'), p = tr.querySelector('[data-f=p]');
    const [v, up] = ['below', 'above'].map(k => { const s = tr.querySelector(`[data-f=${k}]`).value.trim(); return s ? parseMoney(s) : 0; });
    if (v === null || up === null) return toast('Напиши сумму числом, можно коротко: 2кк или 500к', null, true);
    act(async () => { await post('fav', { id, on: true, q: q ? +q.value : -1, p: p ? +p.value : -1, below: v, above: up }); if (t.dataset.f === 'below') toast(v ? 'Сообщу, когда будет дешевле ' + rub(v) : 'Больше не жду, пока подешевеет'); if (t.dataset.f === 'above') toast(up ? 'Сообщу, когда будут брать от ' + rub(up) : 'Больше не жду, пока подорожает'); await refresh(); if (!main.contains(document.activeElement) || document.activeElement === t) { t.blur(); paintPage(); } });
  }
});
document.addEventListener('input', e => {
  if (e.target.dataset.own && own) own[e.target.dataset.own] = e.target.value;
  if (e.target.dataset.axis && itemView) slide(e.target.dataset.axis, +e.target.value);
});
// Если вставили сразу обе строки, раскладываем их по своим полям.
document.addEventListener('paste', e => {
  const shot = view === 'worth' && !itemView && [...e.clipboardData.files].find(f => f.type.startsWith('image/'));
  if (shot) { e.preventDefault(); return act(() => sendShot(shot)); }
  if (e.target.id !== 'kid' && e.target.id !== 'ksec') return;
  const k = parseKey(e.clipboardData.getData('text'));
  if (k.id && k.secret) { e.preventDefault(); $('#kid').value = k.id; $('#ksec').value = k.secret; }
});
// Занята ли клавиша, программа узнаёт чуть позже, поэтому перечитываем настройки.
const late = () => setTimeout(async () => { await refresh(); if (view === 'setup' && !itemView && S.config.overlayErr) paintPage(); }, 500);
const cashIn = $('#cashIn');
async function saveCash() {
  const v = cashIn.value.trim() ? parseMoney(cashIn.value) : null;
  if (v === null) throw new Error('Напиши сумму числом, можно коротко: 2кк или 500к');
  await post('balance', { price: v }); cashIn.blur(); $('#cashOk').hidden = true; await refresh();
  toast('В кармане ' + rub(v) + ', пересчитал сделки');
}
cashIn.onfocus = () => { $('#cashOk').hidden = false; cashIn.value = S && S.wallet.known ? num(S.wallet.balance) : ''; cashIn.select(); };
cashIn.onblur = () => setTimeout(() => { if (document.activeElement !== $('#cashOk')) paint(); }, 150);
cashIn.onkeydown = e => { if (e.key === 'Escape') cashIn.blur(); };
let rz; addEventListener('resize', () => { clearTimeout(rz); rz = setTimeout(() => { if (itemView && itemView.data) drawItem(); else if (view === 'stock') paint(); }, 200); });

(async () => {
  items = await (await fetch('/items.json')).json();
  items.forEach(i => { byId[i.id] = i; i.l = (i.n + ' ' + i.e).toLowerCase().replace(/ё/g, 'е'); });
  await refresh();
  setInterval(() => { if (!document.hidden) refresh(); }, 15000);
})();
setTimeout(() => tellTabs('hi'), 400); // сразу после открытия браузер ещё не решил, какая вкладка на виду
