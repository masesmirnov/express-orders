import { picture, bag as bagPicture, door, mount } from './pictures.js';

const AISLES = [
  { category: 'dairy', title: 'Молочное и яйца', nav: 'Молочное' },
  { category: 'produce', title: 'Овощи и фрукты', nav: 'Овощи и фрукты' },
  { category: 'bakery', title: 'Хлеб и выпечка', nav: 'Хлеб' },
  { category: 'meat', title: 'Мясо и рыба', nav: 'Мясо и рыба' },
  { category: 'ready', title: 'Готовая еда', nav: 'Готовое' },
  { category: 'grocery', title: 'Бакалея', nav: 'Бакалея' },
  { category: 'drinks', title: 'Напитки', nav: 'Напитки' },
  { category: 'sweets', title: 'Сладкое и снеки', nav: 'Сладкое' },
];
const HOME_TITLE = document.title;
const CATALOG_PAGE = 200;
const ORDERS_PAGE = 200;
const MAX_QUANTITY = 99;
const FEED_RETRY_MIN = 2000;
const FEED_RETRY_MAX = 30000;
const POLL_INTERVAL = 5000;
const MOSCOW = [37.6176, 55.7558];
const FLAT = /(?:кв\.?|квартира)\s*№?\s*(\d{1,4}[а-яa-z]?)/i;
const PIN = '<svg viewBox="0 0 32 40" aria-hidden="true"><path d="M16 38.5S3 27 3 16a13 13 0 0 1 26 0c0 11-13 22.5-13 22.5z"/><circle cx="16" cy="16" r="5"/></svg>';

const STATUS = { new: 'Принят', processing: 'Собирается', completed: 'Выдан', cancelled: 'Отменён' };
const ACTIVE = ['new', 'processing'];
const SESSION_EXPIRED = 'Сессия истекла, войдите снова.';
const OFFLINE = 'Нет связи с сервером. Проверьте подключение и повторите.';
const PROBLEMS = {
  VALIDATION_ERROR: 'Проверьте введённые данные и повторите.',
  UNAUTHORIZED: SESSION_EXPIRED,
  FORBIDDEN: 'Это действие вам недоступно.',
  OUT_OF_STOCK: 'Каких-то товаров уже не хватает, они отмечены в пакете.',
  PRODUCT_UNAVAILABLE: 'Один из товаров сняли с продажи, он отмечен в пакете.',
  PRODUCT_NOT_FOUND: 'Этого товара больше нет на полках.',
  RESERVATION_EXPIRED: 'Оформление шло слишком долго, резерв снят. Подтвердите заказ ещё раз.',
  EMPTY_CART: 'Пакет пуст.',
  INVALID_CREDENTIALS: 'Неверный логин или пароль',
  LOGIN_TAKEN: 'Логин уже занят',
  ORDER_NOT_FOUND: 'Такого заказа нет.',
  ADDRESS_NOT_FOUND: 'Этого адреса больше нет. Выберите другой.',
  TOO_MANY_ADDRESSES: 'Адресов уже десять. Удалите лишний, чтобы добавить новый.',
  INVALID_STATUS_TRANSITION: 'Этот заказ уже нельзя отменить.',
  CONCURRENT_UPDATE: 'Заказ только что изменился, проверьте его статус.',
  SERVICE_UNAVAILABLE: 'Сервис временно недоступен. Попробуйте через несколько секунд.',
  CHECKOUT_UNAVAILABLE: 'Оформление временно недоступно.',
  TIMEOUT: 'Сервис не успел ответить. Повторите действие.',
  PAYMENTS_UNAVAILABLE: 'Оплата картой сейчас недоступна.',
  PAYMENT_PROVIDER_ERROR: 'ЮKassa не ответила. Попробуйте оплатить ещё раз.',
  ORDER_NOT_PAYABLE: 'Этот заказ уже нельзя оплатить.',
};

const $ = (id) => document.getElementById(id);
const narrow = matchMedia('(max-width: 45rem)');
const icon = {
  plus: '<svg class="ic" viewBox="0 0 20 20" aria-hidden="true"><path d="M10 4v12M4 10h12"/></svg>',
  minus: '<svg class="ic" viewBox="0 0 20 20" aria-hidden="true"><path d="M4 10h12"/></svg>',
  cross: '<svg class="ic" viewBox="0 0 20 20" aria-hidden="true"><path d="M5 5l10 10M15 5L5 15"/></svg>',
};

const goods = new Map();
const busy = new Set();
const trip = { order: null, history: [], payment: null, asking: false, timer: 0 };
let session = loadSession();
let cart = { items: [], total_price: 0, delivery_price: 0, free_delivery_from: 0 };
let addresses = [];
let orders = [];
let catalogLoaded = false;
let aisleOn = '';
let query = '';
let after = '#/account';
let wanted = 0;
let checkoutKey = null;
let note = '';
let feedAbort = null;
let feedLive = false;
let reloadTimer = 0;
let routed = false;
let maps = null;
let picker = null;

const esc = (text) => String(text).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
const money = (kop) => `${Math.floor(kop / 100).toLocaleString('ru-RU')}${kop % 100 ? `<span class="visually-hidden">,</span><span class="kop">${String(kop % 100).padStart(2, '0')}</span>` : ''} <span class="rub">₽</span>`;
const plain = (kop) => `${Math.ceil(kop / 100).toLocaleString('ru-RU')} ₽`;
const count = (n) => `${n} ${n % 10 === 1 && n % 100 !== 11 ? 'товар' : n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 12 || n % 100 > 14) ? 'товара' : 'товаров'}`;
const hm = (date) => date.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
const when = (date) => {
  const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(date).setHours(0, 0, 0, 0)) / 864e5);
  return `${days === 0 ? 'Сегодня' : days === 1 ? 'Вчера' : date.toLocaleDateString('ru-RU', { day: 'numeric', month: 'long' })}, ${hm(date)}`;
};
const short = (date) => (new Date().toDateString() === date.toDateString() ? hm(date) : when(date));
const active = (order) => ACTIVE.includes(order.status);
const customer = () => session?.role === 'customer';
const inBag = (id) => cart.items.find((item) => item.product_id === id)?.quantity || 0;
const pic = (id) => goods.get(id)?.pic || picture('');
const pics = (order) => bagPicture(order.items.map((item) => goods.get(item.product_id)?.image || ''));
const flat = (line) => line?.match(FLAT)?.[1];
const place = (address) => (address.label ? `${address.label}, ${address.line}` : address.line);
const chosen = () => addresses.find((address) => address.id === Number(localStorage.getItem('address'))) || addresses[0];

function loadSession() {
  try {
    const saved = JSON.parse(sessionStorage.getItem('session'));
    return saved && saved.expiresAt > Date.now() ? saved : null;
  } catch {
    return null;
  }
}

function saveSession(login, token) {
  const payload = JSON.parse(atob(token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')));
  session = { login, token, role: payload.role, userId: Number(payload.sub), expiresAt: payload.exp * 1000 };
  sessionStorage.setItem('session', JSON.stringify(session));
}

function signOut(reason) {
  sessionStorage.removeItem('session');
  session = null;
  cart = { items: [], total_price: 0, delivery_price: 0, free_delivery_from: 0 };
  addresses = [];
  orders = [];
  checkoutKey = null;
  note = '';
  stopFeed();
  drawAll();
  go('#/login');
  say(reason);
}

function say(text) {
  $('alert').textContent = text || '';
  $('alert').hidden = !text;
}

async function api(method, path, body, headers = {}) {
  const options = { method, headers: { ...headers } };
  if (session) options.headers.Authorization = `Bearer ${session.token}`;
  if (body !== undefined) {
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(body);
  }

  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error(OFFLINE);
  }
  if (response.status === 204) return null;
  const data = await response.json().catch(() => null);
  if (response.ok) return data;

  const problem = new Error(PROBLEMS[data?.code] || `Что-то пошло не так (ошибка ${response.status}). Повторите действие.`);
  problem.code = data?.code;
  if (response.status === 401 && session && !path.startsWith('/api/v1/auth/')) {
    problem.expired = true;
    signOut(SESSION_EXPIRED);
  }
  throw problem;
}

async function attempt(action) {
  say('');
  try {
    await action();
  } catch (problem) {
    if (!problem.expired) say(problem.message);
  }
}

async function loadCatalog() {
  const products = [];
  for (let page = null; !page || page.length === CATALOG_PAGE;) {
    page = await api('GET', `/api/v1/catalog/products?limit=${CATALOG_PAGE}&offset=${products.length}`);
    products.push(...page);
  }
  goods.clear();
  for (const product of products) {
    if (AISLES.some((aisle) => aisle.category === product.category)) goods.set(product.id, { ...product, pic: picture(product.image), left: Math.min(product.stock, MAX_QUANTITY) });
  }
  catalogLoaded = true;
}

function setCart(next) {
  const lines = (value) => value.items.map((item) => `${item.product_id}:${item.quantity}`).join();
  if (lines(next) !== lines(cart)) checkoutKey = null;
  cart = next;
}

async function loadAccount() {
  if (!customer()) return;
  const [nextCart, nextAddresses, nextOrders] = await Promise.all([
    api('GET', '/api/v1/cart'),
    api('GET', '/api/v1/addresses'),
    api('GET', `/api/v1/orders?sort=newest&limit=${ORDERS_PAGE}`),
  ]);
  setCart(nextCart);
  addresses = nextAddresses;
  orders = nextOrders;
}

async function loadOrders() {
  orders = await api('GET', `/api/v1/orders?sort=newest&limit=${ORDERS_PAGE}`);
  drawOrders();
}

async function loadTrip(id, announce) {
  const [order, history, payment] = await Promise.all([api('GET', `/api/v1/orders/${id}`), api('GET', `/api/v1/orders/${id}/history`),
    api('GET', `/api/v1/orders/${id}/payment`).catch((problem) => (problem.code === 'PAYMENT_NOT_FOUND' ? { status: 'none' } : null))]);
  if (trip.order?.id !== id) return;
  const changed = order.status !== trip.order.status || payment?.status !== trip.payment?.status;
  trip.order = order;
  trip.history = history;
  trip.payment = payment;
  if (changed) trip.asking = false;
  paintOrder(announce && changed);
  watchTrip();
}

function watchTrip() {
  clearInterval(trip.timer);
  if (trip.order && active(trip.order) && !feedLive) trip.timer = setInterval(() => attempt(() => loadTrip(trip.order.id, true)), POLL_INTERVAL);
}

function stopFeed() {
  feedAbort?.abort();
  feedAbort = null;
  feedLive = false;
}

async function followFeed() {
  stopFeed();
  if (!customer()) return;
  const controller = new AbortController();
  feedAbort = controller;
  const { signal } = controller;
  let failures = 0;
  let connected = false;

  while (!signal.aborted) {
    try {
      const response = await fetch('/api/v1/events/stream', { headers: { Authorization: `Bearer ${session.token}` }, signal });
      if (response.status === 401) {
        signOut(SESSION_EXPIRED);
        return;
      }
      if (response.ok) {
        failures = 0;
        feedLive = true;
        watchTrip();
        if (connected) onEvent();
        connected = true;
        const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
        let buffer = '';
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += value;
          let end;
          while ((end = buffer.indexOf('\n\n')) >= 0) {
            const message = buffer.slice(0, end);
            buffer = buffer.slice(end + 2);
            if (message.startsWith('data: ')) onEvent();
          }
        }
      } else {
        failures += 1;
      }
    } catch {
      if (signal.aborted) return;
      failures += 1;
    }
    feedLive = false;
    watchTrip();
    const delay = failures ? Math.min(FEED_RETRY_MAX, FEED_RETRY_MIN * 2 ** (failures - 1)) : FEED_RETRY_MIN;
    await new Promise((resolve) => setTimeout(resolve, delay));
  }
}

function onEvent() {
  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(() => attempt(async () => {
    await Promise.all([loadOrders(), trip.order && loadTrip(trip.order.id, true)]);
    if (['orders', 'account'].includes(document.body.dataset.view) && !document.activeElement.matches('input, textarea') && !picker) route(true);
  }), 300);
}

async function change(id, by, from) {
  if (!customer()) {
    wanted = id;
    after = location.hash.startsWith('#/') ? location.hash : '#shelves';
    go('#/login');
    return;
  }
  if (busy.has(id)) return;
  const item = goods.get(id);
  const quantity = Math.max(0, Math.min(item ? item.left : 0, inBag(id) + by));
  const slot = from && from.closest('[data-ctl]');
  const inSheet = from && $('sheet').contains(from);
  const index = slot ? [...document.querySelectorAll(`[data-ctl="${id}"]`)].indexOf(slot) : -1;
  busy.add(id);
  document.querySelectorAll(`[data-ctl="${id}"] button`).forEach((button) => { button.disabled = true; });
  try {
    setCart(await api('PUT', `/api/v1/cart/items/${id}`, { quantity }));
  } finally {
    busy.delete(id);
    drawControls(id);
    drawBag();
  }
  if (index < 0) return;
  const next = inSheet ? $('sheet').querySelector(`[data-ctl="${id}"]`) : document.querySelectorAll(`[data-ctl="${id}"]`)[index];
  const target = next && (next.querySelector(by > 0 ? '[data-add]:not(:disabled)' : '[data-sub]') || next.querySelector('button:not(:disabled)'));
  (target || (inSheet ? $('sheetclose') : null))?.focus();
}

async function again(id) {
  const order = orders.find((one) => one.id === id) || trip.order;
  for (const line of order.items) {
    const item = goods.get(line.product_id);
    const quantity = item ? Math.min(item.left, inBag(item.id) + line.quantity) : 0;
    if (quantity > inBag(line.product_id)) setCart(await api('PUT', `/api/v1/cart/items/${item.id}`, { quantity }));
  }
  drawShelves();
  drawBag();
  $('sheet').showModal();
}

async function signIn(form) {
  const reg = form.dataset.mode === 'register';
  const login = form.login.value.trim(), password = form.password.value;
  const errors = {};
  if (reg) {
    if ([...login].length < 3 || [...login].length > 64) errors.login = 'Логин должен быть от 3 до 64 символов';
    if (new TextEncoder().encode(password).length < 8) errors.password = 'Пароль должен быть не короче 8 символов';
    else if (new TextEncoder().encode(password).length > 72) errors.password = 'Пароль слишком длинный: не больше 72 байт';
  } else {
    if (!login) errors.login = 'Введите логин';
    if (!password) errors.password = 'Введите пароль';
  }
  if (!Object.keys(errors).length) {
    try {
      if (reg) await api('POST', '/api/v1/auth/register', { login, password });
      saveSession(login, (await api('POST', '/api/v1/auth/login', { login, password })).access_token);
    } catch (problem) {
      if (problem.code === 'LOGIN_TAKEN') errors.login = problem.message;
      else if (problem.code === 'INVALID_CREDENTIALS' || problem.code === 'VALIDATION_ERROR') errors.password = problem.message;
      else throw problem;
    }
  }
  ['login', 'password'].forEach((name) => {
    form[name].setAttribute('aria-invalid', name in errors);
    $(`${name}-err`).hidden = !(name in errors);
    $(`${name}-err`).textContent = errors[name] || '';
  });
  const first = ['login', 'password'].find((name) => name in errors);
  if (first) { form[first].focus(); return; }
  if (!customer()) { location.href = '/console/'; return; }

  await loadAccount();
  followFeed();
  drawAll();
  const next = after, add = wanted;
  wanted = 0;
  go(next);
  if (add) await change(add, 1);
}

async function addAddress(form) {
  const field = form.line;
  const line = field.value.trim();
  field.setAttribute('aria-invalid', !line);
  $('line-err').hidden = Boolean(line);
  if (!line) { field.focus(); return null; }
  const added = await api('POST', '/api/v1/addresses', { label: form.label.value, line, entrance: form.entrance.value, floor: form.floor.value });
  addresses.push(added);
  localStorage.setItem('address', added.id);
  fillPlaces();
  return added;
}

function loadMaps() {
  maps ??= fetch('/assets/maps.json').then((response) => response.json()).then((keys) => new Promise((resolve, reject) => {
    if (!Object.values(keys).every(Boolean)) throw new Error('no map keys');
    const script = document.createElement('script');
    script.src = `https://api-maps.yandex.ru/v3/?${new URLSearchParams({ apikey: keys.key, lang: 'ru_RU' })}`;
    script.onload = () => (window.ymaps3 ? resolve(ymaps3.ready.then(() => keys)) : reject());
    script.onerror = reject;
    document.head.append(script);
  }));
  return maps;
}

async function yandex(url, params) {
  const response = await fetch(`${url}?${new URLSearchParams(params)}`);
  if (!response.ok) throw new Error(response.status);
  return response.json();
}

async function geocode(apikey, params) {
  const data = await yandex('https://geocode-maps.yandex.ru/v1/', { apikey, format: 'json', lang: 'ru_RU', results: 1, ...params });
  const found = data.response.GeoObjectCollection.featureMember[0]?.GeoObject;
  return found && { name: found.name, at: found.Point.pos.split(' ').map(Number) };
}

async function drawMap(box) {
  if (box === picker?.box) return;
  picker?.map?.destroy();
  picker = box && { box };
  if (!box) return;
  try {
    const keys = await loadMaps();
    if (picker?.box !== box) return;
    const { YMap, YMapDefaultSchemeLayer, YMapDefaultFeaturesLayer, YMapMarker, YMapListener } = ymaps3;
    const field = $('line');
    let asked = 0, typing = 0;
    const fill = async (at) => {
      const ask = ++asked;
      const found = await geocode(keys.geocoder, { geocode: at.join(), kind: 'house' }).catch(() => null);
      if (ask !== asked || !found) return;
      const apt = flat(field.value);
      field.value = apt ? `${found.name}, кв. ${apt}` : found.name;
    };
    const pin = document.createElement('div');
    pin.className = 'pin';
    pin.innerHTML = PIN;
    const put = (at) => {
      marker.update({ coordinates: at });
      fill(at);
    };
    const marker = new YMapMarker({ coordinates: MOSCOW, draggable: true, onDragEnd: put }, pin);
    box.hidden = false;
    const map = new YMap(box, { location: { center: MOSCOW, zoom: 11 }, mode: 'raster', distributionPosition: 'top left', behaviors: ['drag', 'pinchZoom', 'scrollZoom'] });
    picker.map = map;
    map.addChild(new YMapDefaultSchemeLayer({})).addChild(new YMapDefaultFeaturesLayer({})).addChild(marker)
      .addChild(new YMapListener({ layer: 'any', onFastClick: (object, event) => object?.type !== 'marker' && put(event.coordinates) }));
    const seek = () => {
      const ask = ++asked;
      clearTimeout(typing);
      typing = setTimeout(async () => {
        if (!box.isConnected) return;
        const text = field.value.replace(FLAT, '').trim();
        if (text.length < 3) return;
        const hit = (await yandex('https://suggest-maps.yandex.ru/v1/suggest', { apikey: keys.suggest, text, lang: 'ru', ll: map.center.join(), spn: '0.5,0.5', types: 'house,street', attrs: 'uri', results: 1 }).catch(() => null))?.results?.[0];
        const found = hit?.uri && await geocode(keys.geocoder, { uri: hit.uri }).catch(() => null);
        if (ask !== asked || !found || !box.isConnected) return;
        marker.update({ coordinates: found.at });
        map.update({ location: { center: found.at, zoom: 16, duration: 300 } });
      }, 500);
    };
    field.addEventListener('input', seek);
    if (field.value) seek();
  } catch {
    box.hidden = true;
  }
}

async function placeOrder(form) {
  const submit = form.querySelector('[type="submit"]');
  let leaving = false;
  submit.disabled = true;
  try {
    const fresh = form.place.value === 'new';
    const address = fresh ? await addAddress(form) : addresses.find((one) => one.id === Number(form.place.value));
    if (!address) return;
    if (fresh) route(true);
    checkoutKey ??= crypto.randomUUID();
    let order;
    try {
      order = await api('POST', '/api/v1/orders/checkout', { address_id: address.id, comment: note }, { 'Idempotency-Key': checkoutKey });
    } catch (problem) {
      if (problem.code === 'ADDRESS_NOT_FOUND') addresses = await api('GET', '/api/v1/addresses');
      if (['OUT_OF_STOCK', 'PRODUCT_UNAVAILABLE', 'EMPTY_CART', 'ADDRESS_NOT_FOUND'].includes(problem.code)) {
        await Promise.allSettled([loadCatalog(), api('GET', '/api/v1/cart').then(setCart)]);
        drawAll();
        route(true);
      }
      if (problem.code === 'TIMEOUT') problem.message = 'Сервис не успел ответить. Подтвердите заказ ещё раз, второй не создастся.';
      throw problem;
    }
    checkoutKey = null;
    note = '';
    orders.unshift(order);
    const started = await api('POST', `/api/v1/orders/${order.id}/payment`).catch((problem) => problem);
    if (started.status === 'pending') {
      leaving = true;
      location.href = started.confirmation_url;
      return;
    }
    await Promise.allSettled([loadCatalog(), api('GET', '/api/v1/cart').then(setCart)]);
    drawAll();
    go(`#/order/${order.id}`);
    if (started instanceof Error && started.code !== 'PAYMENTS_UNAVAILABLE') throw started;
  } finally {
    submit.disabled = leaving;
  }
}

async function pay(id) {
  const started = await api('POST', `/api/v1/orders/${id}/payment`);
  if (started.status === 'pending') location.href = started.confirmation_url;
  else await loadTrip(id, true);
}

async function cancelOrder() {
  const { id } = trip.order;
  try {
    await api('PATCH', `/api/v1/orders/${id}/status`, { status: 'cancelled' });
  } finally {
    await Promise.allSettled([loadTrip(id, true), loadOrders()]);
    ($('o-acts')?.querySelector('button') || $('o-title'))?.focus();
  }
}

function control(item) {
  const n = inBag(item.id);
  const name = esc(item.name);
  if (!item.left && !n) return `<button class="sq" type="button" disabled aria-label="${name}: нет в наличии">${icon.plus}</button>`;
  if (!n) return `<button class="sq" type="button" data-add="${item.id}" aria-label="В пакет: ${name}">${icon.plus}</button>`;
  return `<div class="qty" role="group" aria-label="${name} в пакете"><button type="button" data-sub="${item.id}" aria-label="Убрать одну">${icon.minus}</button><output>${n}</output><button type="button" data-add="${item.id}" aria-label="Добавить ещё"${n >= item.left ? ' disabled' : ''}>${icon.plus}</button></div>`;
}

function drawControls(id) {
  const item = goods.get(id);
  if (item) document.querySelectorAll(`#shelves [data-ctl="${id}"], #view [data-ctl="${id}"]`).forEach((ctl) => { ctl.innerHTML = control(item); });
}

function stock(item) {
  if (!item.left) return ', нет в наличии';
  return item.left < 5 ? `, осталось ${item.left}` : '';
}

function shelfItem(item) {
  return `<li class="item${item.left ? '' : ' out'}"><div class="stand">${item.pic}</div><div class="rail"><h3 class="name">${esc(item.name)}</h3><p class="meta">${esc(item.weight)}${stock(item)}</p><div class="buy"><span class="price">${money(item.price)}</span><span class="ctl" data-ctl="${item.id}">${control(item)}</span></div></div></li>`;
}

function aisles() {
  return AISLES.map((aisle) => ({ ...aisle, items: [...goods.values()].filter((item) => item.category === aisle.category) })).filter((aisle) => aisle.items.length);
}

function drawShelves() {
  if (!catalogLoaded) return;
  const needle = query.toLowerCase().replaceAll('ё', 'е').trim();
  const html = aisles().map((aisle) => {
    if (aisleOn && aisleOn !== aisle.category) return '';
    const items = aisle.items.filter((item) => item.name.toLowerCase().replaceAll('ё', 'е').includes(needle));
    return items.length ? `<section class="aisle"><div class="container"><h2>${aisle.title}</h2></div><ul class="container shelf">${items.map(shelfItem).join('')}</ul></section>` : '';
  }).join('');
  const none = goods.size ? `На полках нет «${esc(query)}»` : 'Полки пока пусты';
  mount($('shelves'), html || `<section class="container none"><img class="cat" src="/assets/cat-search.webp" width="1200" height="261" alt=""><h2>${none}</h2>${goods.size ? '<button class="btn" type="button" data-reset>Показать все ряды</button>' : ''}</section>`);
}

function drawTabs() {
  $('tabs').innerHTML = [{ category: '', nav: 'Все ряды' }, ...aisles()].map((aisle) => `<button class="tab" type="button" data-aisle="${aisle.category}" aria-pressed="${aisleOn === aisle.category}">${aisle.nav}</button>`).join('');
}

function shortage(line) {
  const left = goods.get(line.product_id)?.left || 0;
  return left ? `Осталось только ${left}` : 'Нет в наличии';
}

function drawBag() {
  const lines = cart.items;
  const units = lines.reduce((sum, line) => sum + line.quantity, 0);
  const left = Math.max(0, cart.free_delivery_from - cart.total_price);
  const share = cart.free_delivery_from ? Math.min(100, Math.round(cart.total_price / cart.free_delivery_from * 100)) : 100;
  const blocked = lines.some((line) => !line.available);
  document.body.classList.toggle('has-bag', units > 0);
  $('count').hidden = !units;
  $('count').textContent = units;
  $('bagbtn').setAttribute('aria-label', units ? `Пакет, ${count(units)}` : 'Пакет пуст');
  $('dock').hidden = !units;
  mount($('dockpics'), lines.slice(-5).map((line) => picture(line.image)).join(''));
  $('dockfree').textContent = left ? `До бесплатной доставки ${plain(left)}` : 'Доставим бесплатно';
  $('dockbar').value = share;
  $('docksum').innerHTML = money(cart.total_price);
  mount($('sheetbag'), bagPicture(lines.map((line) => line.image)));
  mount($('sheetbody'), units
    ? `<ul class="lines">${lines.map((line) => { const item = goods.get(line.product_id) || { id: line.product_id, name: line.name, left: 0 }; return `<li class="line">${picture(line.image)}<div><h3 class="name">${esc(line.name || `Товар № ${line.product_id}`)}</h3><p class="meta">${line.available ? esc(line.weight) : `<span class="err">${shortage(line)}</span>`}</p></div><span class="price">${money(line.subtotal)}</span><span class="ctl" data-ctl="${line.product_id}">${control(item)}</span></li>`; }).join('')}</ul>`
    : '<div class="empty"><img class="cat" src="/assets/cat-bag.webp" width="540" height="718" alt=""><p>В пакете пока пусто. Снимите что-нибудь с полки, и оно окажется здесь.</p><button class="btn" type="button" data-close>Вернуться к полкам</button></div>');
  $('sheetfoot').hidden = !units;
  $('sheetfoot').innerHTML = `<dl class="totals"><dt>Товары</dt><dd>${money(cart.total_price)}</dd><dt>Доставка</dt><dd>${cart.delivery_price ? money(cart.delivery_price) : 'бесплатно'}</dd><dt class="sum">Итого</dt><dd class="sum">${money(cart.total_price + cart.delivery_price)}</dd></dl>` +
    (left ? `<div class="free"><span>Ещё ${plain(left)}, и доставка станет бесплатной</span><progress max="100" value="${share}" aria-label="До бесплатной доставки"></progress></div>` : '') +
    (blocked ? '<p class="note">Уберите отмеченные товары или уменьшите количество, чтобы оформить заказ.</p>' : '') +
    `<button class="btn btn-primary" type="button" data-order${blocked ? ' disabled' : ''}>Оформить заказ</button>`;
  $('dockgo').disabled = blocked;
}

function orderItem(order) {
  const meta = `${STATUS[order.status]}, ${when(new Date(order.created_at)).toLowerCase()}`;
  return `<li class="item${order.status === 'cancelled' ? ' out' : ''}"><a class="stand" href="#/order/${order.id}" tabindex="-1" aria-hidden="true">${pics(order)}</a><div class="rail"><p class="name"><a href="#/order/${order.id}">Заказ № ${order.id}</a></p><p class="meta">${meta}</p><div class="buy"><span class="price">${money(order.total_price + order.delivery_price)}</span>${active(order) ? '' : `<button class="btn" type="button" data-again="${order.id}">Повторить</button>`}</div></div></li>`;
}

function drawOrders() {
  const list = orders.slice(0, 4);
  $('orders').hidden = !list.length;
  mount($('ordershelf'), list.map(orderItem).join(''));
  $('acctname').textContent = !session ? 'Войти' : customer() ? session.login : 'Консоль';
  $('acct').href = session && !customer() ? '/console/' : '#/account';
}

function fillPlaces() {
  const at = chosen();
  $('addrbox').hidden = !addresses.length;
  $('addr').innerHTML = '<button type="button"><selectedcontent></selectedcontent></button>' + addresses.map((address) => `<option value="${address.id}">${esc(narrow.matches ? address.label || address.line : place(address))}</option>`).join('');
  if (at) $('addr').value = at.id;
}

function drawAll() {
  drawTabs();
  drawShelves();
  drawOrders();
  drawBag();
  fillPlaces();
}

const head = (title, lede) => `<div class="container view-head"><h1 tabindex="-1">${title}</h1>${lede ? `<p>${lede}</p>` : ''}</div>`;
const rows = (lines) => `<ul class="rows">${lines.map((line) => { const id = line.product_id; const weight = line.weight || goods.get(id)?.weight; return `<li class="row">${pic(id)}<div><p class="name">${esc(line.name)}</p><p class="meta">${line.quantity} × ${esc(weight || 'шт.')}</p></div><span class="price">${money(line.subtotal ?? line.price * line.quantity)}</span></li>`; }).join('')}</ul>`;
const picks = (legend, extra) => `<fieldset class="picks"><legend>${legend}</legend>${addresses.map((address) => `<label class="pick"><input type="radio" name="place" value="${address.id}"${address === chosen() ? ' checked' : ''}><span>${esc(place(address))}${address.entrance || address.floor ? `<span class="meta">${esc([address.entrance && `подъезд ${address.entrance}`, address.floor && `этаж ${address.floor}`].filter(Boolean).join(', '))}</span>` : ''}</span>${extra ? extra(address) : ''}</label>`).join('')}</fieldset>`;
const addressFields = `<div class="field"><label for="line">Улица, дом, квартира</label><input id="line" name="line" maxlength="200" autocomplete="street-address" aria-describedby="line-err"><p class="err" id="line-err" hidden>Введите адрес</p></div>
  <div class="map" id="map" hidden></div>
  <div class="pair">
    <div class="field"><label for="entrance">Подъезд</label><input id="entrance" name="entrance" inputmode="numeric" maxlength="10" autocomplete="off"></div>
    <div class="field"><label for="floor">Этаж</label><input id="floor" name="floor" inputmode="numeric" maxlength="10" autocomplete="off"></div>
  </div>
  <div class="field"><label for="label">Название</label><input id="label" name="label" maxlength="40" autocomplete="off" aria-describedby="label-hint"><p class="hint" id="label-hint">Например, «Дом» или «Работа». Можно не заполнять.</p></div>`;

function authView(mode, title, lede) {
  const reg = mode === 'register';
  return '<div class="auth">' + head(title || (reg ? 'Регистрация' : 'Вход'), lede) + `<div class="container"><form class="form" id="auth" data-mode="${mode}" novalidate>
    <div class="field"><label for="login">Логин</label><input id="login" name="login" autocomplete="username" autocapitalize="none" spellcheck="false" aria-describedby="${reg ? 'login-hint ' : ''}login-err">${reg ? '<p class="hint" id="login-hint">От 3 до 64 символов</p>' : ''}<p class="err" id="login-err" hidden></p></div>
    <div class="field"><label for="password">Пароль</label><input id="password" name="password" type="password" autocomplete="${reg ? 'new-password' : 'current-password'}" aria-describedby="${reg ? 'password-hint ' : ''}password-err">${reg ? '<p class="hint" id="password-hint">Не короче 8 символов</p>' : ''}<p class="err" id="password-err" hidden></p></div>
    <button class="btn btn-primary" type="submit">${reg ? 'Зарегистрироваться' : 'Войти'}</button>
    <p>${reg ? 'Уже есть логин? <a href="#/login">Войти</a>' : 'Впервые здесь? <a href="#/register">Зарегистрироваться</a>'}</p>
  </form></div></div>`;
}

function gate(lede) {
  after = location.hash;
  return authView('login', 'Сначала войдите', lede);
}

function checkoutView() {
  if (!customer()) return gate('Пакет подождёт: после входа вернём вас к оформлению.');
  if (!cart.items.length) return head('Пакет пуст', 'Оформлять пока нечего: снимите что-нибудь с полки.') + '<div class="container"><a class="btn btn-primary" href="#shelves">К полкам</a></div>';
  const blocked = cart.items.some((line) => !line.available);
  return head('Оформление') + `<form class="container cols" id="checkout" novalidate>
    <div class="form">
      ${addresses.length ? picks('Куда везём').replace('</fieldset>', '<label class="pick"><input type="radio" name="place" value="new"><span>Новый адрес</span></label></fieldset>') : '<input type="hidden" name="place" value="new">'}
      <div class="form" id="newplace"${addresses.length ? ' hidden' : ''}>${addressFields}</div>
      <div class="field"><label for="note">Комментарий курьеру</label><textarea id="note" name="note" rows="3" maxlength="300">${esc(note)}</textarea></div>
    </div>
    <div class="recap">
      <h2>В пакете</h2>
      ${rows(cart.items)}
      <dl class="totals"><dt>Товары</dt><dd>${money(cart.total_price)}</dd><dt>Доставка</dt><dd>${cart.delivery_price ? money(cart.delivery_price) : 'бесплатно'}</dd><dt class="sum">Итого</dt><dd class="sum">${money(cart.total_price + cart.delivery_price)}</dd></dl>
      ${blocked ? '<p class="err">Каких-то товаров уже не хватает. Откройте пакет и уберите отмеченное.</p>' : ''}
      <button class="btn btn-primary" type="submit"${blocked ? ' disabled' : ''}>Подтвердить заказ</button>
      <p><a href="#shelves">Вернуться к полкам</a></p>
    </div>
  </form>`;
}

function ordersView() {
  if (!customer()) return gate('Заказы видны только после входа.');
  if (!orders.length) return head('Заказов пока нет', 'Соберите первый пакет, и он встанет на эту полку.') + '<div class="container"><img class="cat" src="/assets/cat-sleep.webp" width="1200" height="222" alt=""><a class="btn btn-primary" href="#shelves">К полкам</a></div>';
  const part = (title, list) => (list.length ? `<section class="aisle"><div class="container"><h2>${title}</h2></div><ul class="container shelf">${list.map(orderItem).join('')}</ul></section>` : '');
  return head('Мои заказы') + part('Сейчас', orders.filter(active)) + part('Раньше', orders.filter((order) => !active(order)));
}

function accountView() {
  if (!customer()) return gate();
  const seen = new Map();
  orders.filter((order) => order.status !== 'cancelled').forEach((order) => order.items.forEach((line) => {
    if (!goods.has(line.product_id)) return;
    const [times, units] = seen.get(line.product_id) || [0, 0];
    seen.set(line.product_id, [times + 1, units + line.quantity]);
  }));
  const usual = [...seen].sort((a, b) => b[1][0] - a[1][0] || b[1][1] - a[1][1]).slice(0, 4).map(([id]) => goods.get(id));
  const now = orders.filter(active), shown = now.length ? now : orders.slice(0, 1);
  const remove = (address) => `<button class="sq" type="button" data-forget="${address.id}" aria-label="Удалить адрес: ${esc(place(address))}">${icon.cross}</button>`;
  return head(esc(session.login)) +
    (usual.length
      ? `<section class="aisle"><div class="container"><h2>Берёте чаще всего</h2></div><ul class="container shelf">${usual.map(shelfItem).join('')}</ul></section>`
      : `<section class="aisle"><div class="container split"><h2>С чего начать</h2><p>Заказов пока нет. Вот первые товары четырёх рядов, остальное <a href="#shelves">на полках</a>.</p></div><ul class="container shelf">${aisles().slice(0, 4).map((aisle) => shelfItem(aisle.items[0])).join('')}</ul></section>`) +
    (shown.length ? `<section class="aisle"><div class="container split"><h2>${now.length ? 'Сейчас в работе' : 'Последний заказ'}</h2><a href="#/orders">Все заказы</a></div><ul class="container shelf">${shown.map(orderItem).join('')}</ul></section>` : '') +
    `<section class="aisle"><div class="container"><h2>Адреса</h2><div class="cols">
      <form class="form" id="places">${addresses.length ? picks('Куда везём сейчас', remove) + '<p class="hint">Отмеченный адрес стоит в шапке и подставится при оформлении.</p>' : '<p>Адресов пока нет. Добавьте первый, и он подставится при оформлении.</p>'}</form>
      <form class="form" id="newaddress" novalidate><h3 class="name">Новый адрес</h3>${addressFields}<button class="btn" type="submit">Добавить адрес</button></form>
    </div><p class="exit"><button class="btn" type="button" data-logout>Выйти</button></p></div></section>`;
}

function orderView(id) {
  if (!customer()) return gate('Заказы видны только после входа.');
  const order = orders.find((one) => one.id === Number(id));
  if (!order) return head('Такого заказа нет', 'Возможно, он оформлен под другим логином.') + '<div class="container"><a class="btn" href="#/orders">Мои заказы</a></div>';
  trip.order = order;
  trip.history = [{ status: 'new', changed_at: order.created_at }];
  trip.payment = null;
  const to = order.delivery;
  const address = to?.address && [to.address, to.entrance && `подъезд ${to.entrance}`, to.floor && `этаж ${to.floor}`].filter(Boolean).join(', ');
  return `<div class="container view-head"><h1 tabindex="-1" id="o-title"></h1><p id="o-lede"></p><p class="visually-hidden" id="o-live" role="status"></p></div>
  <div class="container trip" id="o-trip">
    <div class="trip-stage" id="o-stage" role="img"><div class="trip-goods">${order.items.slice(0, 5).map((line) => pic(line.product_id)).join('')}</div><div class="trip-bag">${pics(order)}</div><img class="trip-cat" src="/assets/cat-door.webp" width="313" height="504" alt=""><div class="trip-door">${door(flat(to?.address), to?.floor && esc(to.floor))}</div></div>
    <ol class="trip-rail" id="o-rail" aria-label="История статусов"></ol>
  </div>
  <div class="container cols">
    <div class="block"><h2>Состав</h2>${rows(order.items)}</div>
    <div class="recap">
      <dl class="totals">${address ? `<dt>Адрес</dt><dd>${esc(address)}</dd>` : ''}${to?.comment ? `<dt>Курьеру</dt><dd>${esc(to.comment)}</dd>` : ''}<dt>Оформлен</dt><dd>${when(new Date(order.created_at))}</dd><dt>Товары</dt><dd>${money(order.total_price)}</dd><dt>Доставка</dt><dd>${order.delivery_price ? money(order.delivery_price) : 'бесплатно'}</dd><dt class="sum">Итого</dt><dd class="sum">${money(order.total_price + order.delivery_price)}</dd></dl>
      <div class="acts" id="o-acts"></div>
      <p><a href="#/orders">Все заказы</a></p>
    </div>
  </div>`;
}

function paintOrder(announce) {
  const order = trip.order, last = new Date(trip.history.at(-1).changed_at);
  const title = `Заказ № ${order.id} ${{ new: 'принят', processing: 'собирается', completed: 'выдан', cancelled: 'отменён' }[order.status]}`;
  const lede = {
    new: 'Товары ещё на полке, сборщик вот-вот возьмёт пакет.',
    processing: 'Товары сняли с полки и складывают в пакет.',
    completed: `Пакет отдали у двери: ${when(last).toLowerCase()}.`,
    cancelled: `Товары вернулись на полку: ${when(last).toLowerCase()}.`,
  }[order.status];
  $('o-title').textContent = title;
  $('o-lede').textContent = lede;
  if (announce) $('o-live').textContent = `${title}. ${lede}`;
  document.title = `${title}, Полка`;
  $('o-trip').dataset.status = order.status;
  $('o-stage').setAttribute('aria-label', lede);
  const times = new Map(trip.history.map((step) => [step.status, new Date(step.changed_at)]));
  const steps = order.status === 'cancelled' ? trip.history.map((step) => step.status) : ['new', 'processing', 'completed'];
  $('o-rail').innerHTML = steps.map((status) => `<li${times.has(status) ? ' data-at' : ''}${status === order.status ? ' aria-current="step"' : ''}><span class="name">${STATUS[status]}</span>${times.has(status) ? `<time>${short(times.get(status))}</time>` : ''}</li>`).join('');
  const paid = { succeeded: '<p>Оплачен картой.</p>', canceled: '<p>Оплата не прошла, деньги не списаны.</p>' }[trip.payment?.status] || '';
  const payable = order.status === 'new' && trip.payment && trip.payment.status !== 'succeeded';
  $('o-acts').innerHTML = paid + (!active(order) ? `<button class="btn btn-primary" type="button" data-again="${order.id}">Повторить заказ</button>`
    : trip.asking ? '<p>Отменить заказ? Товары вернутся на полку.</p><button class="btn" type="button" data-cancel="yes">Да, отменить</button><button class="btn" type="button" data-cancel="no">Не отменять</button>'
    : `${payable ? '<button class="btn btn-primary" type="button" data-pay>Оплатить картой</button>' : ''}<button class="btn" type="button" data-cancel="ask">Отменить заказ</button>`);
}

function go(hash) {
  if (location.hash !== hash) {
    routed = true;
    location.hash = hash;
  }
  route();
}

function route(keep) {
  const hash = location.hash, parts = hash.startsWith('#/') ? hash.slice(2).split('/') : [];
  const name = parts[0] || 'home', home = name === 'home';
  const views = { checkout: checkoutView, orders: ordersView, account: accountView, order: orderView, login: () => (wanted ? authView('login', 'Сначала войдите', 'Товар ляжет в пакет сразу после входа.') : authView('login')), register: () => authView('register') };
  const same = keep === true && trip.order && name === 'order';
  if (same) return;
  clearInterval(trip.timer);
  trip.order = null;
  trip.asking = false;
  if (keep !== true) say('');
  if (!['login', 'register'].includes(name)) wanted = 0;
  if (!['login', 'register'].includes(name) && views[name]) after = '#/account';
  $('home').hidden = !home;
  $('view').hidden = home;
  document.body.dataset.view = name;
  if ($('sheet').open && keep !== true) $('sheet').close();
  if (home) {
    $('view').innerHTML = '';
    drawMap();
    document.title = HOME_TITLE;
    const target = hash.length > 1 && !hash.startsWith('#/') && document.getElementById(hash.slice(1));
    if (target) target.scrollIntoView({ behavior: 'instant' }); else if (hash) window.scrollTo({ top: 0, behavior: 'instant' });
    return;
  }
  mount($('view'), (views[name] || (() => head('Такой страницы нет') + '<div class="container"><a class="btn" href="#shelves">К полкам</a></div>'))(parts[1]));
  drawMap();
  const title = $('view').querySelector('h1');
  if (trip.order) {
    paintOrder(false);
    attempt(() => loadTrip(trip.order.id, false));
  } else {
    document.title = `${title.textContent}, Полка`;
  }
  if (keep === true) return;
  window.scrollTo({ top: 0, behavior: 'instant' });
  title.focus({ preventScroll: true });
}

document.addEventListener('click', (event) => {
  const el = event.target.closest('[data-add], [data-sub], [data-aisle], [data-again], [data-reset], [data-close], [data-order], [data-cancel], [data-pay], [data-forget], [data-logout]');
  if (!el) return;
  const data = el.dataset;
  if (data.add) attempt(() => change(Number(data.add), 1, el));
  else if (data.sub) attempt(() => change(Number(data.sub), -1, el));
  else if ('aisle' in data) { aisleOn = data.aisle; drawTabs(); drawShelves(); $('tabs').querySelector('[aria-pressed="true"]').focus(); if ($('shelves').getBoundingClientRect().top < 0) $('shelves').scrollIntoView(); }
  else if (data.again) attempt(() => again(Number(data.again)));
  else if ('reset' in data) { query = ''; aisleOn = ''; $('q').value = ''; drawTabs(); drawShelves(); }
  else if ('close' in data) $('sheet').close();
  else if ('order' in data) go('#/checkout');
  else if ('pay' in data) { el.disabled = true; attempt(() => pay(trip.order.id).finally(() => { el.disabled = false; })); }
  else if (data.cancel === 'yes') { el.disabled = true; attempt(cancelOrder); }
  else if (data.cancel) { trip.asking = data.cancel === 'ask'; paintOrder(false); $('o-acts').querySelector('button').focus(); }
  else if (data.forget) attempt(async () => {
    await api('DELETE', `/api/v1/addresses/${data.forget}`);
    addresses = addresses.filter((address) => address.id !== Number(data.forget));
    fillPlaces();
    route(true);
    ($('places').querySelector('input, button') || $('line')).focus();
  });
  else if ('logout' in data) signOut();
});
$('q').addEventListener('input', (event) => { query = event.target.value; drawShelves(); if (document.body.dataset.view !== 'home') location.hash = '#shelves'; });
$('search').addEventListener('submit', (event) => { event.preventDefault(); go('#shelves'); });
$('addr').addEventListener('change', () => {
  localStorage.setItem('address', $('addr').value);
  document.querySelectorAll('[name="place"]').forEach((radio) => { radio.checked = radio.value === $('addr').value; });
  if ($('newplace')) $('newplace').hidden = true;
});
document.addEventListener('change', (event) => {
  if (event.target.name !== 'place') return;
  if ($('newplace')) $('newplace').hidden = event.target.value !== 'new';
  if (event.target.value === 'new') return;
  localStorage.setItem('address', event.target.value);
  $('addr').value = event.target.value;
});
document.addEventListener('input', (event) => { if (event.target.id === 'note') note = event.target.value; });
document.addEventListener('focusin', (event) => { if (event.target.closest('#newplace, #newaddress')) drawMap($('map')); });
document.addEventListener('submit', (event) => {
  const form = event.target;
  if (!form.closest('#view')) return;
  event.preventDefault();
  if (form.id === 'auth') attempt(() => signIn(form));
  else if (form.id === 'checkout') attempt(() => placeOrder(form));
  else if (form.id === 'newaddress') attempt(async () => { if (await addAddress(form)) { route(true); $('places').querySelector('input:checked').focus(); } });
});
narrow.addEventListener('change', fillPlaces);
addEventListener('hashchange', () => {
  if (routed) routed = false; else route();
});
$('bagbtn').addEventListener('click', () => $('sheet').showModal());
$('dockgo').addEventListener('click', () => $('sheet').showModal());
$('sheetclose').addEventListener('click', () => $('sheet').close());
$('sheet').addEventListener('click', (event) => { if (event.target === $('sheet')) $('sheet').close(); });

document.documentElement.classList.add('js');
drawOrders();
drawBag();
attempt(async () => {
  try {
    await Promise.all([loadCatalog(), loadAccount()]);
  } finally {
    drawAll();
    route(true);
  }
  followFeed();
});
