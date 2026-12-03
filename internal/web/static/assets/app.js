const app = document.getElementById('app');

const PRODUCTS_PAGE = 24;
const ORDERS_PAGE = 20;
const FEED_LENGTH = 40;

const money = new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB' });
const clock = new Intl.DateTimeFormat('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const stamp = new Intl.DateTimeFormat('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });

const STATUS = { new: 'Новый', processing: 'Собирается', completed: 'Выдан', cancelled: 'Отменён' };
const NEXT = {
  new: [['processing', 'Взять в сборку'], ['cancelled', 'Отменить заказ']],
  processing: [['completed', 'Выдать покупателю'], ['cancelled', 'Отменить заказ']],
};
const EVENT = { 'order.created': 'создан', 'order.status_changed': 'сменил статус' };
const PROBLEMS = {
  OUT_OF_STOCK: 'Товара не хватает на остатке. Уменьшите количество и оформите заново.',
  PRODUCT_UNAVAILABLE: 'Один из товаров снят с продажи. Уберите его из корзины.',
  RESERVATION_EXPIRED: 'Оформление шло слишком долго, резерв снят. Оформите заказ ещё раз.',
  EMPTY_CART: 'Корзина пуста.',
  INVALID_CREDENTIALS: 'Неверный логин или пароль.',
  LOGIN_TAKEN: 'Такой логин уже занят.',
  INVALID_STATUS_TRANSITION: 'Этот заказ уже нельзя перевести в такой статус.',
  CONCURRENT_UPDATE: 'Заказ только что изменил кто-то другой. Обновите список.',
  FORBIDDEN: 'Это действие доступно только оператору.',
  SERVICE_UNAVAILABLE: 'Сервис временно недоступен. Попробуйте через несколько секунд.',
  CHECKOUT_UNAVAILABLE: 'Оформление временно недоступно.',
  TIMEOUT: 'Сервис не успел ответить. Повторите действие: второй заказ не создастся.',
};

const state = {
  session: loadSession(),
  products: [],
  productsDone: false,
  cart: { items: [], total_price: 0 },
  orders: [],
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
let reloadTimer = null;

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

function signOut() {
  sessionStorage.removeItem('session');
  state.session = null;
  state.cart = { items: [], total_price: 0 };
  state.orders = [];
  state.open = null;
  state.feed = [];
  stopFeed();
  location.hash = '#/';
  render();
}

const isOperator = () => state.session?.role === 'operator';
const isCustomer = () => state.session?.role === 'customer';

async function api(method, path, body, headers = {}) {
  const options = { method, headers: { ...headers } };
  if (state.session) options.headers.Authorization = `Bearer ${state.session.token}`;
  if (body !== undefined) {
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(body);
  }

  const response = await fetch(path, options);
  if (response.status === 204) return null;
  const data = await response.json().catch(() => null);
  if (response.ok) return data;

  if (response.status === 401 && state.session && !path.startsWith('/api/v1/auth/')) signOut();
  const problem = new Error(PROBLEMS[data?.code] || data?.error || `Ошибка ${response.status}`);
  problem.code = data?.code;
  throw problem;
}

async function attempt(action, keepMessage) {
  if (!keepMessage) state.message = null;
  try {
    await action();
  } catch (problem) {
    state.message = { text: problem.message };
  }
  render();
}

async function loadProducts(reset) {
  const offset = reset ? 0 : state.products.length;
  const page = await api('GET', `/api/v1/catalog/products?limit=${PRODUCTS_PAGE}&offset=${offset}`);
  state.products = reset ? page : state.products.concat(page);
  state.productsDone = page.length < PRODUCTS_PAGE;
}

async function loadCart() {
  if (isCustomer()) state.cart = await api('GET', '/api/v1/cart');
}

async function loadOrders(reset) {
  const offset = reset ? 0 : state.orders.length;
  const limit = reset ? Math.max(ORDERS_PAGE, state.orders.length) : ORDERS_PAGE;
  const status = state.statusFilter ? `&status=${state.statusFilter}` : '';
  const page = await api('GET', `/api/v1/orders?sort=newest&limit=${Math.min(limit, 200)}&offset=${offset}${status}`);
  state.orders = reset ? page : state.orders.concat(page);
  state.ordersDone = page.length < (reset ? limit : ORDERS_PAGE);
}

async function openOrder(id) {
  if (state.open?.id === id) {
    state.open = null;
    return;
  }
  const [order, history] = await Promise.all([
    api('GET', `/api/v1/orders/${id}`),
    api('GET', `/api/v1/orders/${id}/history`),
  ]);
  state.open = { id, order, history };
}

async function setQuantity(productId, quantity) {
  state.cart = quantity > 0
    ? await api('PUT', `/api/v1/cart/items/${productId}`, { quantity })
    : (await api('DELETE', `/api/v1/cart/items/${productId}`), await api('GET', '/api/v1/cart'));
}

async function checkout() {
  state.checkoutKey ??= crypto.randomUUID();
  const order = await api('POST', '/api/v1/orders/checkout', undefined, { 'Idempotency-Key': state.checkoutKey });
  state.checkoutKey = null;
  state.message = { text: `Заказ № ${order.id} оформлен на ${money.format(order.total_price / 100)}.`, good: true };
  state.fresh.add(order.id);
  await Promise.all([loadCart(), loadProducts(true)]);
  location.hash = '#/orders';
}

async function changeStatus(id, status) {
  await api('PATCH', `/api/v1/orders/${id}/status`, { status });
  state.open = null;
  await Promise.all([loadOrders(true), openOrder(id)]);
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

async function followFeed() {
  stopFeed();
  feedAbort = new AbortController();
  const { signal } = feedAbort;

  while (!signal.aborted) {
    try {
      const response = await fetch('/api/v1/events/stream', {
        headers: { Authorization: `Bearer ${state.session.token}` },
        signal,
      });
      if (response.status === 503) {
        state.feedProblem = 'Лента недоступна: шлюз запущен без Kafka.';
        render();
        return;
      }
      if (!response.ok) return;
      state.feedProblem = '';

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
    } catch {
      if (signal.aborted) return;
    }
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
}

function onEvent(event) {
  state.feed.unshift(event);
  state.feed.length = Math.min(state.feed.length, FEED_LENGTH);
  state.fresh.add(event.order_id);
  render();

  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(() => attempt(() => loadOrders(true)), 400);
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
        ? [h('span', {}, state.session.login), h('button', { class: 'button plain', onclick: signOut }, 'Выйти')]
        : h('a', { class: 'button', href: '#/login' }, 'Войти'),
    ),
  );
}

function message() {
  return state.message && h('p', { class: state.message.good ? 'message good' : 'message', role: 'status' }, state.message.text);
}

function productCard(product) {
  const inCart = state.cart.items.find((item) => item.product_id === product.id)?.quantity || 0;
  const stock = product.stock === 0
    ? h('span', { class: 'muted' }, 'Нет в наличии')
    : h('span', { class: product.stock <= 5 ? 'low' : 'muted' }, product.stock > 99 ? 'В наличии' : `Осталось ${product.stock}`);

  let action = null;
  if (!state.session) {
    action = h('a', { class: 'button', href: '#/login' }, 'В корзину');
  } else if (isCustomer() && inCart > 0) {
    action = h('div', { class: 'stepper' },
      h('button', { 'aria-label': 'Убрать одну штуку', onclick: () => attempt(() => setQuantity(product.id, inCart - 1)) }, '−'),
      h('span', {}, inCart),
      h('button', { 'aria-label': 'Добавить одну штуку', disabled: inCart >= product.stock, onclick: () => attempt(() => setQuantity(product.id, inCart + 1)) }, '+'),
    );
  } else if (isCustomer()) {
    action = h('button', { class: 'button', disabled: product.stock === 0, onclick: () => attempt(() => setQuantity(product.id, 1)) }, 'В корзину');
  }

  return h('article', { class: 'product' },
    h('div', { class: 'name' }, product.name),
    stock,
    h('div', { class: 'row' },
      h('span', { class: 'price number' }, money.format(product.price / 100)),
      action,
    ),
  );
}

function cartPanel() {
  const items = state.cart.items;
  return h('aside', { class: 'panel sticky' },
    h('h2', {}, 'Корзина'),
    items.length === 0
      ? h('p', { class: 'empty' }, 'Добавьте товары из каталога.')
      : [
        h('ul', { class: 'lines' }, items.map((item) => h('li', {},
          h('span', {}, `${item.name} × ${item.quantity}`),
          h('span', { class: 'number' }, money.format(item.subtotal / 100)),
        ))),
        h('div', { class: 'total' }, h('span', {}, 'Итого'), h('span', { class: 'number' }, money.format(state.cart.total_price / 100))),
        h('button', { class: 'button primary wide', onclick: () => attempt(checkout) }, 'Оформить заказ'),
        h('button', { class: 'button plain wide', onclick: () => attempt(async () => { await api('DELETE', '/api/v1/cart'); await loadCart(); }) }, 'Очистить корзину'),
      ],
  );
}

function catalogView() {
  const list = h('section', {},
    h('div', { class: 'products' }, state.products.map(productCard)),
    !state.productsDone && h('button', { class: 'button more', onclick: () => attempt(() => loadProducts(false)) }, 'Показать ещё'),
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
      h('button', { class: index === 0 ? 'button primary' : 'button', onclick: () => attempt(() => changeStatus(order.id, status)) }, title))),
  ));
}

function ordersTable() {
  const columns = isOperator() ? 5 : 4;
  const rows = state.orders.flatMap((order) => {
    const open = state.open?.id === order.id;
    const classes = ['clickable', open && 'open', state.fresh.has(order.id) && 'fresh'].filter(Boolean).join(' ');
    return [
      h('tr', { class: classes, onclick: () => attempt(() => openOrder(order.id)) },
        h('td', { class: 'number' }, `№ ${order.id}`),
        isOperator() && h('td', { class: 'number optional' }, `покупатель ${order.customer_id}`),
        h('td', { class: 'number right' }, money.format(order.total_price / 100)),
        h('td', { class: `status-${order.status}` }, statusName(order.status)),
        h('td', { class: 'muted number optional' }, stamp.format(new Date(order.created_at))),
      ),
      open && orderDetails(columns),
    ];
  });

  return h('section', { class: 'panel' },
    h('div', { class: 'toolbar' },
      h('select', {
        'aria-label': 'Статус заказов',
        onchange: (event) => attempt(() => { state.statusFilter = event.target.value; state.open = null; return loadOrders(true); }),
      }, [['', 'Все статусы'], ...Object.entries(STATUS)].map(([value, title]) =>
        h('option', { value, selected: state.statusFilter === value }, title))),
    ),
    state.orders.length === 0
      ? h('p', { class: 'empty' }, isOperator() ? 'Заказов с таким статусом нет.' : 'Заказов пока нет. Соберите корзину в каталоге.')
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
    !state.ordersDone && h('button', { class: 'button more', onclick: () => attempt(() => loadOrders(false)) }, 'Показать ещё'),
  );
}

function feedPanel() {
  return h('aside', { class: 'panel sticky' },
    h('h2', {}, 'Лента событий'),
    state.feedProblem
      ? h('p', { class: 'empty' }, state.feedProblem)
      : state.feed.length === 0
        ? h('p', { class: 'empty' }, 'События из Kafka появятся здесь, как только с заказами что-то произойдёт.')
        : h('ul', { class: 'feed' }, state.feed.map((event) => h('li', {},
          h('span', { class: 'when' }, clock.format(new Date(event.occurred_at)).slice(0, 8)),
          h('span', {}, `Заказ № ${event.order_id} ${EVENT[event.type] || event.type}: ${statusName(event.status).toLowerCase()}`),
        ))),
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
    if (form.reportValidity()) attempt(() => signIn(form, register));
  };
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

function render() {
  const view = ['#/orders', '#/login'].includes(location.hash) ? location.hash : '#/';
  const content = view === '#/orders' ? ordersView() : view === '#/login' ? loginView() : catalogView();
  app.replaceChildren(h('div', { class: 'shell' }, header(view), h('main', {}, content)));
}

async function enter() {
  await Promise.all([
    loadProducts(true),
    loadCart(),
    state.session ? loadOrders(true) : null,
  ]);
  if (isOperator()) followFeed();
}

window.addEventListener('hashchange', () => {
  const justDone = state.message?.good;
  if (!justDone) state.message = null;
  if (location.hash === '#/orders' && state.session) attempt(() => loadOrders(true), justDone);
  else render();
});

render();
attempt(enter);
