const assert = require('assert');
const state = { apiBaseUrl: 'https://ops.example.test', corpId: 'corp' };
global.getApp = () => ({ globalData: state });
let authCalls = 0;
let loginCalls = 0;
let bindingState = '';
let stored;
let rejectNext = false;
let sdkErrorNext = false;
let socketClosedNext = false;
let expectDT = false;
let probeState = "expired";
let rejectAlways = false;
let requestCalls = 0;
 global.dd = {
  getStorageSync() { return { data: stored }; },
  setStorageSync({ data }) { stored = data; },
  removeStorageSync() { stored = null; },
  getAuthCode({ success }) {
    authCalls++;
    setImmediate(() => success({ authCode: 'code-' + authCalls }));
  },
   httpRequest(opts) {
    assert.strictEqual(opts.headers['X-Ops-Miniapp'], '1');
    const path = opts.url.replace(state.apiBaseUrl, '');
    if (path === '/api/dingtalk/miniapp/login') {
      loginCalls++;
      assert.strictEqual(opts.headers.Authorization, undefined);
      assert.strictEqual(opts.method, 'POST');
      assert.strictEqual(opts.headers['Content-Type'], 'application/x-www-form-urlencoded');
      assert.strictEqual(opts.headers['content-type'], undefined, 'native bridge must see one Content-Type header');
      assert.strictEqual(typeof opts.data, 'object');
      assert.strictEqual(opts.data.auth_code, 'code-' + authCalls);
      if (bindingState) {
        opts.success({ status: 200, data: { state: bindingState, message: bindingState === 'pending' ? '待审批' : '已撤销' } });
      } else {
        opts.success({ status: 200, data: { token: 'token-' + loginCalls, expires_in: 3600, username: 'reader' } });
      }
      return;
    }
    requestCalls++;
    assert.ok(opts.headers.Authorization);
    if (opts.method === 'POST') {
      assert.strictEqual(opts.headers['Content-Type'], 'application/json');
      assert.strictEqual(typeof opts.data, 'string', 'JSON body must be explicitly serialized');
      assert.doesNotThrow(() => JSON.parse(opts.data));
    }
    if (expectDT) {
      assert.strictEqual(opts.impl, 'dt');
      expectDT = false;
    }
    if (socketClosedNext) {
      socketClosedNext = false;
      if (opts.method === 'GET') expectDT = true;
      return opts.fail({ error: 12, errorMsg: 'socket is closed' });
    }
    if (path === "/api/dingtalk/miniapp/session") {
      opts.success({ status: 200, data: { state: probeState } });
    } else if (sdkErrorNext) {
      sdkErrorNext = false;
      opts.fail({ error: 19, errorMessage: "HTTP error" });
    } else if (rejectAlways || rejectNext) {
      rejectNext = false;
      opts.success({ status: 401, data: { code: 'session_expired', error: 'expired' } });
    } else if (path === '/forbidden') {
      opts.fail({ statusCode: 403, data: { error: 'forbidden' } });
    } else if (path === '/html') {
      opts.success({ status: 200, data: '<html>login</html>' });
    } else if (path.indexOf('/api/dingtalk/miniapp/web-session?') === 0) {
      assert.strictEqual(decodeURIComponent(path.split('target=')[1]), '/f/errmon/detail?event=42');
      opts.success({ status: 200, data: { path: '/api/dingtalk/miniapp/web-login?code=abc_123' } });
    } else if (path === '/api/dingtalk/miniapp/bootstrap') {
      opts.success({ status: 200, data: { features: [], stations: [], perms: { errmon: 'read' }, user: { username: 'reader' } } });
    } else {
      opts.success({ status: 200, data: { ok: true } });
    }
  }
};

const api = require('../services/api');
const ui = require('../services/workspace');

async function run() {
  const result = await Promise.all([api.call('/one'), api.call('/two'), api.bootstrap()]);
  assert.strictEqual(authCalls, 1, 'concurrent calls must share authCode exchange');
  assert.strictEqual(loginCalls, 1);
  assert.strictEqual(ui.can(result[2], 'errmon'), true);
  assert.strictEqual(ui.can(result[2], 'userbalance'), false);
  let beforeSocket = requestCalls;
  socketClosedNext = true;
  assert.deepStrictEqual(await api.call('/one'), {ok: true});
  assert.strictEqual(requestCalls - beforeSocket, 2, 'socket error retries a read once');
  assert.strictEqual(authCalls, 1, 'transport recovery does not exchange an auth code');
  assert.strictEqual(expectDT, false);
  beforeSocket = requestCalls;
  socketClosedNext = true;
  await assert.rejects(api.call('/write', {method:'POST'}), e => e.sdkCode === 12);
  assert.strictEqual(requestCalls - beforeSocket, 1, 'socket error must not replay a write');

  rejectNext = true;
  assert.deepStrictEqual(await api.call('/one'), { ok: true });
  assert.strictEqual(authCalls, 2, '401 should refresh and retry once');

  await assert.rejects(api.call('/forbidden'), e => e.code === 403);
  assert.strictEqual(authCalls, 2, '403 must not trigger another login');
  await assert.rejects(api.call('/html'), e => e.code === 0);
  assert.strictEqual((await api.webSession('/f/errmon/detail?event=42')).path, '/api/dingtalk/miniapp/web-login?code=abc_123');

  rejectNext = true;
  await assert.rejects(api.call('/write', { method: 'POST' }), e => e.code === 401);
  assert.strictEqual(authCalls, 2, 'write must not be repeated');
  rejectAlways = true;
  const before = requestCalls;
  await assert.rejects(api.call('/one'), e => e.code === 401);
  assert.strictEqual(requestCalls - before, 2, 'only one automatic retry');
  assert.strictEqual(stored, null);
  rejectAlways = false;
  await api.call('/one');
  const authBeforeProbe = authCalls;
  sdkErrorNext = true;
  assert.deepStrictEqual(await api.call('/one'), { ok: true });
  assert.strictEqual(authCalls, authBeforeProbe + 1, 'status-only probe should renew an expired session');
  probeState = 'valid';
  sdkErrorNext = true;
  await assert.rejects(api.call('/one'), e => e.reason === 'http_status_unknown');
  assert.strictEqual(authCalls, authBeforeProbe + 1, 'generic business error must not refresh a valid session');
  api.clearToken();
  bindingState = 'pending';
  const beforePending = requestCalls;
  await assert.rejects(api.bootstrap(), e => e.reason === 'binding_pending');
  assert.strictEqual(stored, null, 'pending identity must not have a local token');
  assert.strictEqual(requestCalls, beforePending, 'pending identity must not access business APIs');
  bindingState = 'blocked';
  await assert.rejects(api.bootstrap(), e => e.reason === 'binding_blocked');
  assert.strictEqual(stored, null);
  bindingState = '';
  await api.bootstrap();
  assert.ok(stored && stored.token, 'approved identity can retry sign in');
  console.log('DingTalk session, permissions, JSON, approvals and handoff regression checks passed');
}

run().catch(error => { console.error(error); process.exitCode = 1; });
