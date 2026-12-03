import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://localhost:8080';
const BUYERS = Number(__ENV.BUYERS || 50);
const PRODUCTS = Number(__ENV.PRODUCTS || 500);
const FIRST_PRODUCT = Number(__ENV.FIRST_PRODUCT || 11);
const JSON_HEADERS = { 'Content-Type': 'application/json' };

const created = new Counter('orders_created');
const cancelled = new Counter('orders_cancelled');

export const options = {
  scenarios: {
    checkout: {
      executor: 'constant-arrival-rate',
      rate: Number(__ENV.RATE || 100),
      timeUnit: '1s',
      duration: __ENV.DURATION || '30s',
      preAllocatedVUs: BUYERS,
      maxVUs: BUYERS,
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{step:cart}': ['p(99)<500'],
    'http_req_duration{step:checkout}': ['p(99)<500'],
    'http_req_duration{step:status}': ['p(99)<500'],
  },
  setupTimeout: '120s',
};

function login(credentials) {
  const response = http.post(`${BASE}/api/v1/auth/login`, JSON.stringify(credentials), { headers: JSON_HEADERS });
  if (response.status !== 200) {
    throw new Error(`login of ${credentials.login} failed: ${response.status} ${response.body}`);
  }
  return response.json('access_token');
}

export function setup() {
  const run = Date.now();
  const tokens = [];
  for (let i = 0; i < BUYERS; i++) {
    const credentials = { login: `load-${run}-${i}`, password: 'load-test-password' };
    const registered = http.post(`${BASE}/api/v1/auth/register`, JSON.stringify(credentials), { headers: JSON_HEADERS });
    if (registered.status !== 201) {
      throw new Error(`registration failed: ${registered.status} ${registered.body}`);
    }
    tokens.push(login(credentials));
  }
  const operator = login({ login: __ENV.OPERATOR_LOGIN || 'operator', password: __ENV.OPERATOR_PASSWORD });
  return { tokens, operator };
}

export default function (data) {
  const buyer = { ...JSON_HEADERS, Authorization: `Bearer ${data.tokens[(__VU - 1) % data.tokens.length]}` };
  const operator = { ...JSON_HEADERS, Authorization: `Bearer ${data.operator}` };
  const product = FIRST_PRODUCT + Math.floor(Math.random() * PRODUCTS);

  const put = http.put(`${BASE}/api/v1/cart/items/${product}`, JSON.stringify({ quantity: 1 }), { headers: buyer, tags: { step: 'cart' } });
  check(put, { 'item is in the cart': (r) => r.status === 200 });

  const key = `${__VU}-${__ITER}-${Date.now()}`;
  const placed = http.post(`${BASE}/api/v1/orders/checkout`, null, {
    headers: { ...buyer, 'Idempotency-Key': key },
    tags: { step: 'checkout' },
  });
  if (!check(placed, { 'order is created': (r) => r.status === 201 })) {
    return;
  }
  created.add(1);

  const order = placed.json('id');
  const next = __ITER % 2 === 0 ? 'cancelled' : 'processing';
  const changed = http.patch(`${BASE}/api/v1/orders/${order}/status`, JSON.stringify({ status: next }), {
    headers: operator,
    tags: { step: 'status' },
  });
  check(changed, { 'status is changed': (r) => r.status === 200 });
  if (next === 'cancelled') {
    cancelled.add(1);
  }
}
