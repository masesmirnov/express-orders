import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://localhost:8080';
const BUYERS = Number(__ENV.BUYERS || 200);
const PRODUCT = Number(__ENV.PRODUCT || 10);
const JSON_HEADERS = { 'Content-Type': 'application/json' };

const bought = new Counter('bought');
const refused = new Counter('refused_out_of_stock');
const unexpected = new Counter('unexpected_answers');

export const options = {
  scenarios: {
    rush: {
      executor: 'per-vu-iterations',
      vus: BUYERS,
      iterations: 1,
      maxDuration: '60s',
    },
  },
  thresholds: {
    unexpected_answers: ['count==0'],
  },
  setupTimeout: '180s',
};

function stockOf(product) {
  const products = http.get(`${BASE}/api/v1/catalog/products?limit=200`).json();
  return products.find((item) => item.id === product).stock;
}

export function setup() {
  const run = Date.now();
  const tokens = [];
  for (let i = 0; i < BUYERS; i++) {
    const credentials = { login: `rush-${run}-${i}`, password: 'load-test-password' };
    http.post(`${BASE}/api/v1/auth/register`, JSON.stringify(credentials), { headers: JSON_HEADERS });
    const loggedIn = http.post(`${BASE}/api/v1/auth/login`, JSON.stringify(credentials), { headers: JSON_HEADERS });
    const token = loggedIn.json('access_token');
    const headers = { ...JSON_HEADERS, Authorization: `Bearer ${token}` };
    http.put(`${BASE}/api/v1/cart/items/${PRODUCT}`, JSON.stringify({ quantity: 1 }), { headers });
    tokens.push(token);
  }
  return { tokens, stockBefore: stockOf(PRODUCT) };
}

export default function (data) {
  const headers = { Authorization: `Bearer ${data.tokens[__VU - 1]}` };
  const placed = http.post(`${BASE}/api/v1/orders/checkout`, null, { headers });

  if (placed.status === 201) {
    bought.add(1);
  } else if (placed.status === 409 && placed.json('code') === 'OUT_OF_STOCK') {
    refused.add(1);
  } else {
    unexpected.add(1);
    console.error(`unexpected answer: ${placed.status} ${placed.body}`);
  }
}

export function teardown(data) {
  const left = stockOf(PRODUCT);
  console.log(`buyers ${BUYERS}, stock before ${data.stockBefore}, stock after ${left}`);
  check(left, { 'stock never goes below zero': (value) => value >= 0 });
}

export function handleSummary(data) {
  const count = (name) => (data.metrics[name] ? data.metrics[name].values.count : 0);
  const line = `bought ${count('bought')}, refused ${count('refused_out_of_stock')}, unexpected ${count('unexpected_answers')}\n`;
  return { stdout: line };
}
