const assert = require('assert');
const fs = require('fs');
const path = require('path');
const state = { apiBaseUrl: 'https://ops.example.test', corpId: 'corp-test' };
global.getApp = () => ({ globalData: state });
let mode = 'auth-denied', authCalls = 0, loginCalls = 0, businessCalls = 0, handoffCalls = 0, stored = null;
let bootstrapMode = '', deferredBootstrap, redirects = [], redirectFails = false;
// Keep watchdog tests deterministic: only intercept the explicit WebView-ready
// deadline, not auth or network timeout timers.
const realSetTimeout = global.setTimeout, realClearTimeout = global.clearTimeout;
const readyTimers = new Map();
global.setTimeout = (fn, delay, ...args) => {
  if (delay !== 20000) return realSetTimeout(fn, delay, ...args);
  const id = {};
  readyTimers.set(id, () => fn(...args));
  return id;
};
global.clearTimeout = id => {
  if (readyTimers.has(id)) readyTimers.delete(id);
  else realClearTimeout(id);
};
global.dd = {
  corpId: 'corp-test',
  getStorageSync() { return { data: stored }; },
  redirectTo({url,success,fail}) {
    redirects.push(url);
    if (redirectFails) fail({});
    else success({});
  },
  setStorageSync({ data }) { stored = data; },
  removeStorageSync() { stored = null; },
  getAuthCode({ corpId, success, fail }) {
    authCalls++;
    assert.strictEqual(corpId, 'corp-test');
    if (mode === 'auth-denied') return fail({ error: 7, errorMessage: '无权调用' });
    success({ authCode: 'single-use-code-' + authCalls });
  },
  httpRequest(opts) {
    const endpoint = opts.url.replace(state.apiBaseUrl, '');
    if (endpoint === '/api/dingtalk/miniapp/login') {
      loginCalls++;
      assert.strictEqual(opts.headers['X-Ops-Auth-Protocol'], '3');
      assert.strictEqual(opts.headers['Content-Type'], 'application/x-www-form-urlencoded');
      assert.strictEqual(opts.data.auth_code, 'single-use-code-' + authCalls);
      if (mode === 'domain-denied') return opts.fail({ error: 11, errorMsg: '无权调用' });
      if (mode === 'backend-fail') return opts.success({ status: 200, data: { state: 'error', stage: 'user_identity', code: 'identity_failed', platform_code: 40078, message: '授权码验证失败' } });
      if (mode === 'pending' || mode === 'blocked') return opts.success({ status: 200, data: { state: mode } });
      return opts.success({ status: 200, data: { token: 'token-' + loginCalls, username: 'employee', expires_in: 12 * 3600 } });
    }
    if (endpoint === '/api/dingtalk/miniapp/bootstrap') {
      const success = () => opts.success({ status: 200, data: {
        user: { username: 'employee' }, features: [], stations: [], perms: {}
      }});
      if (bootstrapMode === 'defer') { deferredBootstrap = success; return; }
      if (bootstrapMode === 'expired') {
        bootstrapMode = '';
        return opts.success({status:401,data:{code:'session_expired'}});
      }
      if (bootstrapMode === 'network') return opts.fail({error:13,errorMessage:'timeout'});
      return success();
    }
    if (endpoint === '/api/dingtalk/miniapp/web-session?target=%2Fminiapp%2Fworkspace') {
      handoffCalls++;
      assert.ok(opts.headers.Authorization);
      return opts.success({ status: 200, data: { path: '/api/dingtalk/miniapp/web-login?code=one_time_' + handoffCalls } });
    }
    businessCalls++;
    throw Error('Unexpected business request: ' + endpoint);
  }
};
const api = require('../services/api');
const ui = require('../services/workspace');
let pageDefinition;
global.Page = value => { pageDefinition = value; };
require('../pages/home/index');
function newPage(options = {}) {
  const p = Object.assign({}, pageDefinition, { data: { ...pageDefinition.data },
    setData(update, callback) { Object.assign(this.data, update); if (callback) callback(); } });
  p.onLoad(options);
  return p;
}
const ready = p => p.onWebMessage({detail:{data:{type:'ops-web-ready-v1'}}});
const recovery = (p,manual=false) => p.onWebMessage({detail:{data:{type:'ops-reauth-v1',manual}}});
let page = newPage();

async function run() {
  assert.strictEqual(page.data.authReady, false);
  await page.onShow();
  assert.strictEqual(authCalls, 0, 'wait for the native page to be ready');
  await page.onReady();
  assert.strictEqual(page.data.authState, 'error');
  assert.ok(page.data.authDetail.includes('钉钉错误码 7'));
  assert.ok(page.data.authDetail.includes('获取钉钉免登授权码'));
  assert.strictEqual(loginCalls, 0);
  mode = 'domain-denied';
  await page.reauthenticate();
  assert.ok(page.data.authMessage.includes('HTTP 可信域名'));
  assert.ok(page.data.authDetail.includes('钉钉错误码 11'));
  mode = 'backend-fail';
  await page.reauthenticate();
  assert.ok(page.data.authDetail.includes('平台错误码 40078'));
  mode = 'pending';
  await page.reauthenticate();
  assert.strictEqual(page.data.authState, 'pending');
  assert.strictEqual(page.data.authReady, false);
  assert.strictEqual(stored, null);
  mode = 'blocked';
  await page.reauthenticate();
  assert.strictEqual(page.data.authState, 'blocked');
  mode = 'approved';
  await page.reauthenticate();
  assert.strictEqual(page.data.authReady, true);
  assert.strictEqual(page.data.url, state.apiBaseUrl + '/api/dingtalk/miniapp/web-login?code=one_time_1&client=dingtalk');
  assert.strictEqual(handoffCalls, 1);
  assert.strictEqual(businessCalls, 0);
  ready(page);
  const originalURL = page.data.url;
  const originalToken = stored.token;
  const originalAuthCalls = authCalls;
  for (let i=0;i<3;i++) {
    page.onHide();
    await page.onShow();
  }
  assert.strictEqual(handoffCalls, 1, 'healthy foreground resume must preserve the H5 workspace');
  assert.strictEqual(authCalls, originalAuthCalls);
  assert.strictEqual(page.data.url, originalURL);
  assert.strictEqual(stored.token, originalToken);
  bootstrapMode = 'network';
  page.onHide();
  await page.onShow();
  assert.strictEqual(page.data.url, originalURL, 'transient network error must not tear down the view');
  assert.strictEqual(stored.token, originalToken);
  bootstrapMode = '';
  page.onWebMessage({ detail: { data: { type: 'untrusted', url: 'https://evil.example' } } });
  assert.strictEqual(redirects.length, 0);

  // Recovery while a resume bootstrap is in flight must be queued, not lost.
  bootstrapMode = 'defer';
  const checking = page.onShow();
  for (let i=0;i<10&&!deferredBootstrap;i++) await Promise.resolve();
  assert.strictEqual(typeof deferredBootstrap,'function');
  await recovery(page);
  assert.strictEqual(redirects.length, 0);
  bootstrapMode = '';
  deferredBootstrap();
  deferredBootstrap = null;
  await checking;
  assert.deepStrictEqual(redirects, ['/pages/home/index?recovery=auto']);
  assert.strictEqual(authCalls, originalAuthCalls, 'WebView recovery does not discard a valid native token');
  assert.strictEqual(handoffCalls, 1, 'old native page must not remount its WebView');
  page.onUnload();
  page = newPage({recovery:'auto'});
  await page.onReady();
  assert.strictEqual(handoffCalls, 2);
  assert.notStrictEqual(page.data.url, originalURL);
  assert.strictEqual(authCalls, originalAuthCalls);
  assert.strictEqual(stored.token, originalToken);
  assert.strictEqual(readyTimers.size, 1);
  ready(page);
  assert.strictEqual(readyTimers.size, 0);

  // Repeated automatic failure must stop at a real native recovery screen.
  await recovery(page);
  assert.strictEqual(redirects[1], '/pages/home/index?recovery=manual');
  page.onUnload();
  page = newPage({recovery:'manual'});
  await page.onReady();
  assert.strictEqual(page.data.url, '');
  assert.strictEqual(page.data.authState, 'error');
  assert.ok(page.data.authButton.includes('重新加载'));
  await page.onShow();
  assert.strictEqual(handoffCalls, 2, 'manual recovery page must not auto-loop');
  await page.reauthenticate();
  assert.strictEqual(handoffCalls, 3);
  assert.strictEqual(authCalls, originalAuthCalls);
  ready(page);

  // Actual expiry must obtain exactly one new auth code, then create a fresh
  // native page using that token, not a second login.
  bootstrapMode = 'expired';
  await page.onShow();
  assert.strictEqual(authCalls, originalAuthCalls + 1);
  assert.notStrictEqual(stored.token, originalToken);
  assert.strictEqual(redirects[2], '/pages/home/index?recovery=auto');
  page.onUnload();
  page = newPage({recovery:'auto'});
  await page.onReady();
  assert.strictEqual(handoffCalls, 4);
  assert.strictEqual(authCalls, originalAuthCalls + 1);
  assert.strictEqual(readyTimers.size, 1);
  // When the known bridge no longer acknowledges the new view, the watchdog
  // provides an in-app fallback instead of requiring the whole app to restart.
  const callback = [...readyTimers.values()][0];
  callback();
  // redirectTo is synchronous in this fixture; drain its promise continuation.
  await Promise.resolve();
  assert.strictEqual(redirects[3], '/pages/home/index?recovery=manual');
  page.onUnload();
  page = newPage({recovery:'manual'});
  await page.onReady();
  await page.reauthenticate();
  ready(page);
  assert.strictEqual(handoffCalls, 5);
  assert.strictEqual(authCalls, originalAuthCalls + 1);

  // Failed platform page replacement must expose a retry state.
  redirectFails = true;
  await recovery(page,true);
  assert.strictEqual(page.data.url,'');
  assert.strictEqual(page.data.authState,'error');
  assert.ok(page.data.authButton.includes('重新加载'));
  redirectFails = false;
  await page.reauthenticate();
  ready(page);
  assert.strictEqual(handoffCalls,6);
  assert.strictEqual(authCalls,originalAuthCalls+1);
  dd.corpId = 'other-corp';
  const previous = authCalls;
  await page.onShow();
  assert.strictEqual(page.data.authReady, false);
  assert.ok(page.data.authMessage.includes('组织'));
  assert.strictEqual(authCalls, previous, 'must not exchange a code for another enterprise');
  assert.strictEqual(stored, null);
  assert.strictEqual(page.data.url, '', 'corporate mismatch removes the WebView');
  const app = JSON.parse(fs.readFileSync(path.join(__dirname,'../app.json'),'utf8'));
  assert.deepStrictEqual(app.pages, ['pages/home/index']);
  assert.strictEqual(app.tabBar, undefined, 'native tabBar must not compete with H5');
  const markup = fs.readFileSync(path.join(__dirname,'../pages/home/index.axml'),'utf8');
  assert.strictEqual((markup.match(/<web-view\b/g) || []).length, 1);
  assert.ok(markup.includes('a:if="{{url}}"') && markup.includes('onMessage="onWebMessage"'));
  assert.ok(ui.authView({ reason: 'binding_pending' }).authMessage.includes('审批'));
  page.onUnload();
  api.clearToken();
  assert.strictEqual(readyTimers.size,0);
  console.log('Automatic auth entry, permission diagnostics, session resume, queued recovery, expiry and WebView rebuild tests passed');
}
run().catch(error => { console.error(error); process.exitCode = 1; }).finally(() => {
  global.setTimeout = realSetTimeout;
  global.clearTimeout = realClearTimeout;
});
