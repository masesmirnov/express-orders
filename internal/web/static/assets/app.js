const app = document.getElementById('app');

const PRODUCTS_PAGE = 24;
const ORDERS_PAGE = 20;
const ORDERS_MAX_PAGE = 200;
const MAX_QUANTITY = 99;
const FEED_LENGTH = 40;
const FEED_RETRY_MIN = 2000;
const FEED_RETRY_MAX = 30000;

const money = new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB' });
const clock = new Intl.DateTimeFormat('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const stamp = new Intl.DateTimeFormat('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });

const STATUS = { new: 'Новый', processing: 'Собирается', completed: 'Выдан', cancelled: 'Отменён' };
const NEXT = {
  new: [['processing', 'Взять в сборку'], ['cancelled', 'Отменить заказ']],
  processing: [['completed', 'Выдать покупателю'], ['cancelled', 'Отменить заказ']],
};
const EVENT = { 'order.created': 'создан', 'order.status_changed': 'сменил статус' };
const SESSION_EXPIRED = 'Сессия истекла, войдите снова.';
const OFFLINE = 'Нет связи с сервером. Проверьте подключение и повторите.';
const FEED_OFFLINE = 'Нет связи с лентой. Переподключаемся.';
const FEED_FORBIDDEN = 'Лента доступна только оператору. Войдите снова.';
const PROBLEMS = {
  INVALID_JSON: 'Сервер не понял запрос. Обновите страницу и повторите.',
  ROUTE_NOT_FOUND: 'Такого адреса нет. Обновите страницу.',
  METHOD_NOT_ALLOWED: 'Это действие здесь недоступно. Обновите страницу.',
  INVALID_ID: 'Неверный номер товара или заказа.',
  INVALID_QUERY: 'Неверные параметры списка. Обновите страницу.',
  VALIDATION_ERROR: 'Проверьте введённые данные и повторите.',
  INVALID_STATUS: 'Такого статуса заказа нет.',
  UNAUTHORIZED: SESSION_EXPIRED,
  OUT_OF_STOCK: 'Каких-то товаров уже не хватает, они отмечены в корзине.',
  PRODUCT_UNAVAILABLE: 'Один из товаров сняли с продажи, он отмечен в корзине.',
  PRODUCT_NOT_FOUND: 'Этого товара больше нет в каталоге. Обновите страницу.',
  RESERVATION_EXPIRED: 'Оформление шло слишком долго, резерв снят. Оформите заказ ещё раз.',
  EMPTY_CART: 'Корзина пуста.',
  INVALID_CREDENTIALS: 'Неверный логин или пароль.',
  LOGIN_TAKEN: 'Такой логин уже занят.',
  ORDER_NOT_FOUND: 'Такого заказа нет.',
  INVALID_STATUS_TRANSITION: 'Этот заказ уже нельзя перевести в такой статус.',
  CONCURRENT_UPDATE: 'Заказ только что изменил кто-то другой, проверьте его статус.',
  FORBIDDEN: 'Это действие доступно только оператору.',
  SERVICE_UNAVAILABLE: 'Сервис временно недоступен. Попробуйте через несколько секунд.',
  CHECKOUT_UNAVAILABLE: 'Оформление временно недоступно.',
  EVENTS_UNAVAILABLE: 'Лента недоступна: шлюз запущен без Kafka.',
  NOT_READY: 'Сервис ещё запускается. Попробуйте через несколько секунд.',
  INTERNAL_ERROR: 'На сервере что-то сломалось. Попробуйте ещё раз чуть позже.',
  REQUEST_CANCELLED: 'Запрос прервался. Повторите действие.',
  TIMEOUT: 'Сервис не успел ответить. Повторите действие.',
  PAYLOAD_TOO_LARGE: 'Слишком большой запрос.',
};
const HTTP_PROBLEMS = {
  400: PROBLEMS.VALIDATION_ERROR,
  401: SESSION_EXPIRED,
  403: PROBLEMS.FORBIDDEN,
  404: PROBLEMS.ROUTE_NOT_FOUND,
  413: PROBLEMS.PAYLOAD_TOO_LARGE,
  500: PROBLEMS.INTERNAL_ERROR,
  502: PROBLEMS.SERVICE_UNAVAILABLE,
  503: PROBLEMS.SERVICE_UNAVAILABLE,
  504: PROBLEMS.TIMEOUT,
};

const state = {
  session: loadSession(),
  products: [],
  productsLoaded: false,
  productsDone: false,
  cart: { items: [], total_price: 0 },
  busy: new Set(),
  orders: [],
  ordersLoaded: false,
  ordersDone: false,
  statusFilter: '',
  open: null,
  feed: [],
  feedProblem: '',
  fresh: new Set(),
  message: null,
  checkoutKey: null,
};

let feedAbort = null;
let ordersAbort = null;
let reloadTimer = null;
let nextFocus = null;

function h(tag, props, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props || {})) {
    if (value === false || value == null) continue;
    if (key.startsWith('on')) node.addEventListener(key.slice(2), value);
    else if (key === 'class') node.className = value;
    else if (value === true) node.setAttribute(key, '');
    else node.setAttribute(key, value);
  }
  for (const child of children.flat()) {
    if (child == null || child === false) continue;
    node.append(child.nodeType ? child : document.createTextNode(String(child)));
  }
  return node;
}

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
  state.session = { login, token, role: payload.role, userId: Number(payload.sub), expiresAt: payload.exp * 1000 };
  sessionStorage.setItem('session', JSON.stringify(state.session));
}

function signOut(reason) {
  sessionStorage.removeItem('session');
  state.session = null;
  state.cart = { items: [], total_price: 0 };
  state.checkoutKey = null;
  state.orders = [];
  state.ordersLoaded = false;
  state.statusFilter = '';
  state.fresh.clear();
  state.open = null;
  state.feed = [];
  state.feedProblem = '';
  state.message = reason ? { text: reason, sticky: true } : null;
  stopFeed();
  ordersAbort?.abort();
  clearTimeout(reloadTimer);
  location.hash = reason ? '#/login' : '#/';
  render();
}

const isOperator = () => state.session?.role === 'operator';
const isCustomer = () => state.session?.role === 'customer';

async function api(method, path, body, headers = {}, signal) {
  const options = { method, headers: { ...headers }, signal };
  if (state.session) options.headers.Authorization = `Bearer ${state.session.token}`;
  if (body !== undefined) {
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(body);
  }

  let response;
  try {
    response = await fetch(path, options);
  } catch (error) {
    if (error.name === 'AbortError') throw error;
    throw new Error(OFFLINE);
  }
  if (response.status === 204) return null;
  const data = await response.json().catch(() => null);
  if (signal?.aborted) throw new DOMException('Request aborted', 'AbortError');
  if (response.ok) return data;

  if (response.status === 401 && state.session && !path.startsWith('/api/v1/auth/')) {
    signOut(SESSION_EXPIRED);
    const problem = new Error(SESSION_EXPIRED);
    problem.sticky = true;
    throw problem;
  }
  const problem = new Error(PROBLEMS[data?.code] || HTTP_PROBLEMS[response.status] || `Что-то пошло не так (ошибка ${response.status}). Повторите действие.`);
  problem.code = data?.code;
  throw problem;
}

async function attempt(action, keepMessage) {
  if (!keepMessage) state.message = null;
  try {
    await action();
  } catch (problem) {
    if (problem.name !== 'AbortError') state.message = { text: problem.message, sticky: problem.sticky };
  }
  render();
}

async function updateOrders(action, quiet) {
  if (!quiet) state.message = null;
  try {
    await action();
  } catch (problem) {
    if (problem.name === 'AbortError') return;
    state.message = { text: problem.message, sticky: problem.sticky };
  }
  updateMessage();
  patch('orders-body', ordersBody);
}

function focusKey(scope) {
  const active = document.activeElement;
  const key = nextFocus || (scope.contains(active) ? active.dataset.focus : null);
  nextFocus = null;
  return key;
}

function restoreFocus(key) {
  if (key) app.querySelector(`[data-focus="${key}"]`)?.focus({ preventScroll: true });
}

function patch(id, build) {
  const node = document.getElementById(id);
  if (!node) return;
  const key = focusKey(node);
  node.replaceWith(build());
  restoreFocus(key);
}

async function loadProducts(reset) {
  const offset = reset ? 0 : state.products.length;
  const page = await api('GET', `/api/v1/catalog/products?limit=${PRODUCTS_PAGE}&offset=${offset}`);
  state.products = reset ? page : state.products.concat(page);
  state.productsDone = page.length < PRODUCTS_PAGE;
  state.productsLoaded = true;
}

function setCart(cart) {
  const lines = (value) => value.items.map((item) => `${item.product_id}:${item.quantity}`).join();
  if (lines(cart) !== lines(state.cart)) state.checkoutKey = null;
  state.cart = cart;
}

async function loadCart() {
  if (isCustomer()) setCart(await api('GET', '/api/v1/cart'));
}

async function loadOrders(reset) {
  ordersAbort?.abort();
  const controller = new AbortController();
  ordersAbort = controller;
  const offset = reset ? 0 : state.orders.length;
  const limit = reset ? Math.min(Math.max(ORDERS_PAGE, state.orders.length), ORDERS_MAX_PAGE) : ORDERS_PAGE;
  const status = state.statusFilter ? `&status=${state.statusFilter}` : '';
  try {
    const page = await api('GET', `/api/v1/orders?sort=newest&limit=${limit}&offset=${offset}${status}`, undefined, {}, controller.signal);
    state.orders = reset ? page : state.orders.concat(page);
    state.ordersDone = page.length < limit;
    state.ordersLoaded = true;
  } finally {
    if (ordersAbort === controller) ordersAbort = null;
  }
}

async function openOrder(id, refresh) {
  if (state.open?.id === id && !refresh) {
    state.open = null;
    return;
  }
  const [order, history] = await Promise.all([
    api('GET', `/api/v1/orders/${id}`),
    api('GET', `/api/v1/orders/${id}/history`),
  ]);
  if (refresh && state.open?.id !== id) return;
  state.open = { id, order, history };
}

async function setQuantity(productId, quantity, focus) {
  if (state.busy.has(productId)) return;
  state.busy.add(productId);
  nextFocus = focus || null;
  for (const button of app.querySelectorAll(`[data-product="${productId}"] button`)) button.disabled = true;
  try {
    setCart(quantity > 0
      ? await api('PUT', `/api/v1/cart/items/${productId}`, { quantity })
      : (await api('DELETE', `/api/v1/cart/items/${productId}`), await api('GET', '/api/v1/cart')));
  } finally {
    state.busy.delete(productId);
  }
}

async function checkout() {
  state.checkoutKey ??= crypto.randomUUID();
  let order;
  try {
    order = await api('POST', '/api/v1/orders/checkout', undefined, { 'Idempotency-Key': state.checkoutKey });
  } catch (problem) {
    if (problem.code === 'OUT_OF_STOCK' || problem.code === 'PRODUCT_UNAVAILABLE') await Promise.allSettled([loadCart(), loadProducts(true)]);
    if (problem.message === PROBLEMS.TIMEOUT) problem.message = 'Сервис не успел ответить. Оформите заказ ещё раз, второй не создастся.';
    throw problem;
  }
  state.checkoutKey = null;
  state.message = { text: `Заказ № ${order.id} оформлен.`, good: true };
  state.fresh.add(order.id);
  location.hash = '#/orders';
  Promise.allSettled([loadCart(), loadProducts(true)]).then(() => {
    if (currentView() === '#/') render();
  });
}

async function changeStatus(id, status) {
  let stale = null;
  try {
    await api('PATCH', `/api/v1/orders/${id}/status`, { status });
  } catch (problem) {
    if (problem.code !== 'INVALID_STATUS_TRANSITION' && problem.code !== 'CONCURRENT_UPDATE') throw problem;
    stale = problem;
  }
  nextFocus = `order-${id}`;
  await Promise.all([loadOrders(true), openOrder(id, true)]);
  if (stale) throw stale;
}

async function signIn(form, register) {
  const credentials = { login: form.login.value.trim(), password: form.password.value };
  if (register) await api('POST', '/api/v1/auth/register', credentials);
  const token = await api('POST', '/api/v1/auth/login', credentials);
  saveSession(credentials.login, token.access_token);
  location.hash = isOperator() ? '#/orders' : '#/';
  await enter();
}

function stopFeed() {
  feedAbort?.abort();
  feedAbort = null;
}

function setFeedProblem(text) {
  if (state.feedProblem === text) return;
  state.feedProblem = text;
  updateFeed();
}

async function followFeed() {
  stopFeed();
  const controller = new AbortController();
  feedAbort = controller;
  const { signal } = controller;
  let connected = false;
  let failures = 0;

  while (!signal.aborted) {
    let problem = FEED_OFFLINE;
    try {
      const response = await fetch('/api/v1/events/stream', {
        headers: { Authorization: `Bearer ${state.session.token}` },
        signal,
      });
      if (response.status === 401 || response.status === 403) {
        signOut(response.status === 401 ? SESSION_EXPIRED : FEED_FORBIDDEN);
        return;
      }
      if (response.ok) {
        failures = 0;
        setFeedProblem('');
        if (connected) scheduleReload();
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
            if (message.startsWith('data: ')) onEvent(JSON.parse(message.slice(6)));
          }
        }
        problem = '';
      } else {
        const data = await response.json().catch(() => null);
        if (data?.code === 'EVENTS_UNAVAILABLE') problem = PROBLEMS.EVENTS_UNAVAILABLE;
      }
    } catch {
      if (signal.aborted) return;
    }
    if (problem) {
      failures += 1;
      setFeedProblem(problem);
    }
    const delay = failures ? Math.min(FEED_RETRY_MAX, FEED_RETRY_MIN * 2 ** (failures - 1)) : FEED_RETRY_MIN;
    await new Promise((resolve) => setTimeout(resolve, delay));
  }
}

function scheduleReload() {
  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(() => updateOrders(() => Promise.all([loadOrders(true), state.open && openOrder(state.open.id, true)]), true), 400);
}

function onEvent(event) {
  state.feed.unshift(event);
  state.feed.length = Math.min(state.feed.length, FEED_LENGTH);
  state.fresh.add(event.order_id);
  updateFeed();
  scheduleReload();
}

function statusName(status) {
  return STATUS[status] || status;
}

function header(view) {
  const link = (hash, title) => h('a', { href: hash, 'aria-current': view === hash ? 'page' : null }, title);
  return h('header', { class: 'top' },
    h('a', { class: 'brand', href: '#/' }, 'Экспресс-заказы'),
    h('nav', { class: 'nav' },
      link('#/', 'Каталог'),
      state.session && link('#/orders', isOperator() ? 'Заказы' : 'Мои заказы'),
    ),
    h('div', { class: 'account' },
      state.session
        ? [h('span', {}, state.session.login), h('button', { class: 'button plain', onclick: () => signOut() }, 'Выйти')]
        : h('a', { class: 'button', href: '#/login' }, 'Войти'),
    ),
  );
}

function messageText() {
  return state.message && h('p', { class: state.message.good ? 'message good' : 'message' }, state.message.text);
}

function message() {
  return h('div', { id: 'message', role: 'status' }, messageText());
}

function updateMessage() {
  const text = messageText();
  document.getElementById('message')?.replaceChildren(...(text ? [text] : []));
}

function productCard(product) {
  const inCart = state.cart.items.find((item) => item.product_id === product.id)?.quantity || 0;
  const busy = state.busy.has(product.id);
  const stock = product.stock === 0
    ? h('span', { class: 'muted' }, 'Нет в наличии')
    : h('span', { class: product.stock <= 5 ? 'low' : 'muted' }, product.stock > 99 ? 'В наличии' : `Осталось ${product.stock}`);

  let action = null;
  if (!state.session) {
    action = h('a', { class: 'button', href: '#/login' }, 'В корзину');
  } else if (isCustomer() && inCart > 0) {
    action = h('div', { class: 'stepper' },
      h('button', {
        'aria-label': 'Убрать одну штуку',
        'data-focus': `dec-${product.id}`,
        disabled: busy,
        onclick: () => attempt(() => setQuantity(product.id, inCart - 1, inCart > 1 ? `dec-${product.id}` : `add-${product.id}`)),
      }, '−'),
      h('span', {}, inCart),
      h('button', {
        'aria-label': 'Добавить одну штуку',
        'data-focus': `inc-${product.id}`,
        disabled: busy || inCart >= Math.min(MAX_QUANTITY, product.stock),
        onclick: () => attempt(() => setQuantity(product.id, inCart + 1, `inc-${product.id}`)),
      }, '+'),
    );
  } else if (isCustomer()) {
    action = h('button', {
      class: 'button',
      'data-focus': `add-${product.id}`,
      disabled: busy || product.stock === 0,
      onclick: () => attempt(() => setQuantity(product.id, 1, `inc-${product.id}`)),
    }, 'В корзину');
  }

  return h('article', { class: 'product', 'data-product': product.id },
    h('div', { class: 'name' }, product.name),
    stock,
    h('div', { class: 'row' },
      h('span', { class: 'price number' }, money.format(product.price / 100)),
      action,
    ),
  );
}

function shortage(item) {
  const stock = state.products.find((product) => product.id === item.product_id)?.stock;
  if (!item.name || stock === 0) return 'Нет в наличии';
  return stock < item.quantity ? `Осталось только ${stock}` : 'Столько нет в наличии';
}

function cartPanel() {
  const items = state.cart.items;
  const blocked = items.some((item) => !item.available);
  return h('aside', { class: 'panel sticky', id: 'cart' },
    h('h2', { tabindex: '-1' }, 'Корзина'),
    items.length === 0
      ? h('p', { class: 'empty' }, 'Добавьте товары из каталога.')
      : [
        h('ul', { class: 'lines' }, items.map((item) => h('li', {},
          h('div', {},
            h('div', {}, `${item.name || `Товар № ${item.product_id}`} × ${item.quantity}`),
            !item.available && h('div', { class: 'problem', 'data-product': item.product_id },
              h('span', { class: 'low' }, shortage(item)),
              h('button', {
                class: 'button plain',
                disabled: state.busy.has(item.product_id),
                onclick: () => attempt(() => setQuantity(item.product_id, 0)),
              }, 'Убрать'),
            ),
          ),
          h('span', { class: 'number' }, money.format(item.subtotal / 100)),
        ))),
        h('div', { class: 'total' }, h('span', {}, 'Итого'), h('span', { class: 'number' }, money.format(state.cart.total_price / 100))),
        blocked && h('p', { class: 'note' }, 'Уберите отмеченные товары или уменьшите количество, чтобы оформить заказ.'),
        h('button', { class: 'button primary wide', disabled: blocked, onclick: () => attempt(checkout) }, 'Оформить заказ'),
        h('button', { class: 'button plain wide', onclick: () => attempt(async () => { await api('DELETE', '/api/v1/cart'); await loadCart(); }) }, 'Очистить корзину'),
      ],
  );
}

function catalogView() {
  const list = h('section', {},
    state.products.length > 0 && h('div', { class: 'products' }, state.products.map(productCard)),
    state.productsLoaded && state.products.length === 0 && h('p', { class: 'empty' }, 'В каталоге пока нет товаров.'),
    state.productsLoaded && !state.productsDone && h('button', { class: 'button more', 'data-focus': 'products-more', onclick: () => attempt(() => loadProducts(false)) }, 'Показать ещё'),
  );
  return [
    h('h1', {}, 'Каталог'),
    message(),
    isCustomer() ? h('div', { class: 'layout' }, list, cartPanel()) : list,
  ];
}

function orderDetails(columns) {
  const { order, history } = state.open;
  const actions = isOperator() ? NEXT[order.status] || [] : [];
  return h('tr', { class: 'details' }, h('td', { colspan: columns },
    h('div', { class: 'grid' },
      h('div', {},
        h('h2', {}, 'Состав'),
        h('ul', { class: 'lines' }, order.items.map((item) => h('li', {},
          h('span', {}, `${item.name} × ${item.quantity}`),
          h('span', { class: 'number' }, money.format(item.price * item.quantity / 100)),
        ))),
      ),
      h('div', {},
        h('h2', {}, 'История'),
        h('ul', { class: 'lines' }, history.map((change) => h('li', {},
          h('span', {}, statusName(change.status)),
          h('span', { class: 'muted number' }, stamp.format(new Date(change.changed_at))),
        ))),
      ),
    ),
    actions.length > 0 && h('div', { class: 'actions' }, actions.map(([status, title], index) =>
      h('button', {
        class: index === 0 ? 'button primary' : 'button',
        'data-focus': `status-${order.id}-${status}`,
        onclick: (event) => {
          for (const button of event.currentTarget.parentNode.children) button.disabled = true;
          updateOrders(() => changeStatus(order.id, status));
        },
      }, title))),
  ));
}

function ordersBody() {
  if (!state.ordersLoaded) return h('div', { id: 'orders-body' });

  const columns = isOperator() ? 5 : 4;
  const rows = state.orders.flatMap((order) => {
    const open = state.open?.id === order.id;
    const classes = ['clickable', open && 'open', state.fresh.has(order.id) && 'fresh'].filter(Boolean).join(' ');
    return [
      h('tr', { class: classes, onclick: () => updateOrders(() => openOrder(order.id)) },
        h('td', { class: 'number' }, h('button', { class: 'expand', 'aria-expanded': String(open), 'data-focus': `order-${order.id}` }, `№ ${order.id}`)),
        isOperator() && h('td', { class: 'number optional' }, order.customer_id),
        h('td', { class: 'number right' }, money.format(order.total_price / 100)),
        h('td', { class: `status-${order.status}` }, statusName(order.status)),
        h('td', { class: 'muted number optional' }, stamp.format(new Date(order.created_at))),
      ),
      open && orderDetails(columns),
    ];
  });

  const empty = state.statusFilter
    ? 'Заказов с таким статусом нет.'
    : isOperator() ? 'Заказов пока нет.' : 'Заказов пока нет. Соберите корзину в каталоге.';
  return h('div', { id: 'orders-body' },
    state.orders.length === 0
      ? h('p', { class: 'empty' }, empty)
      : h('table', {},
        h('thead', {}, h('tr', {},
          h('th', {}, 'Заказ'),
          isOperator() && h('th', { class: 'optional' }, 'Покупатель'),
          h('th', { class: 'right' }, 'Сумма'),
          h('th', {}, 'Статус'),
          h('th', { class: 'optional' }, 'Создан'),
        )),
        h('tbody', {}, rows),
      ),
    !state.ordersDone && h('button', { class: 'button more', 'data-focus': 'orders-more', onclick: () => updateOrders(() => loadOrders(false)) }, 'Показать ещё'),
  );
}

function ordersTable() {
  return h('section', { class: 'panel' },
    isOperator() && h('div', { class: 'toolbar' },
      h('select', {
        'aria-label': 'Статус заказов',
        onchange: (event) => {
          state.statusFilter = event.target.value;
          state.open = null;
          updateOrders(() => loadOrders(true));
        },
      }, [['', 'Все статусы'], ...Object.entries(STATUS)].map(([value, title]) =>
        h('option', { value, selected: state.statusFilter === value }, title))),
    ),
    ordersBody(),
  );
}

function feedItems() {
  return state.feed.map((event) => h('li', {},
    h('span', { class: 'when' }, clock.format(new Date(event.occurred_at)).slice(0, 8)),
    h('span', {}, `Заказ № ${event.order_id} ${EVENT[event.type] || event.type}: ${statusName(event.status).toLowerCase()}`),
  ));
}

function feedBody() {
  return h('div', { id: 'feed-body' },
    state.feedProblem
      ? h('p', { class: 'empty' }, state.feedProblem)
      : state.feed.length === 0
        ? h('p', { class: 'empty' }, 'События из Kafka появятся здесь, как только с заказами что-то произойдёт.')
        : h('ul', { class: 'feed', id: 'feed-list' }, feedItems()),
  );
}

function updateFeed() {
  const list = document.getElementById('feed-list');
  if (list && state.feed.length > 0 && !state.feedProblem) list.replaceChildren(...feedItems());
  else patch('feed-body', feedBody);
}

function feedPanel() {
  return h('aside', { class: 'panel sticky' },
    h('h2', {}, 'Лента событий'),
    feedBody(),
  );
}

function ordersView() {
  if (!state.session) {
    location.hash = '#/login';
    return [];
  }
  return [
    h('h1', {}, isOperator() ? 'Заказы' : 'Мои заказы'),
    message(),
    isOperator() ? h('div', { class: 'layout' }, ordersTable(), feedPanel()) : ordersTable(),
  ];
}

function loginView() {
  const submit = (register) => (event) => {
    event.preventDefault();
    const form = event.target.closest('form');
    if (!form.reportValidity()) return;
    for (const button of form.querySelectorAll('button')) button.disabled = true;
    attempt(() => signIn(form, register));
  };
  if (state.session) {
    location.replace(isOperator() ? '#/orders' : '#/');
    return [];
  }
  return [
    h('h1', {}, 'Вход'),
    message(),
    h('form', { class: 'form', onsubmit: submit(false) },
      h('label', {}, 'Логин', h('input', { type: 'text', name: 'login', required: true, minlength: 3, maxlength: 64, autocomplete: 'username' })),
      h('label', {}, 'Пароль', h('input', { type: 'password', name: 'password', required: true, minlength: 8, maxlength: 72, autocomplete: 'current-password' })),
      h('button', { class: 'button primary', type: 'submit' }, 'Войти'),
      h('button', { class: 'button', type: 'button', onclick: submit(true) }, 'Зарегистрироваться'),
    ),
  ];
}

function currentView() {
  return ['#/orders', '#/login'].includes(location.hash) ? location.hash : '#/';
}

function render() {
  const key = focusKey(app);
  const view = currentView();
  const content = view === '#/orders' ? ordersView() : view === '#/login' ? loginView() : catalogView();
  app.replaceChildren(h('div', { class: 'shell' }, header(view), h('main', {}, content)));
  restoreFocus(key);
}

async function enter() {
  if (isOperator()) followFeed();
  await Promise.all([
    loadProducts(true),
    loadCart(),
    state.session ? loadOrders(true) : null,
  ]);
}

window.addEventListener('hashchange', () => {
  const justDone = (state.message?.good || state.message?.sticky) && !state.message.shown;
  if (justDone) state.message.shown = true;
  else state.message = null;
  if (location.hash === '#/orders' && state.session) attempt(() => loadOrders(true), justDone);
  else render();
});

render();
attempt(enter);
