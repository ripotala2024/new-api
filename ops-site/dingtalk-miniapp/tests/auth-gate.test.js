const assert = require('assert');
const fs = require('fs');
const path = require('path');
const state = { apiBaseUrl: 'https://ops.example.test', corpId: 'corp-test' };
global.getApp = () => ({ globalData: state });
let mode = 'auth-denied', authCalls = 0, loginCalls = 0, businessCalls = 0, stored = null;
global.dd = {
  corpId: 'corp-test',
  getStorageSync() { return { data: stored }; },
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
      return opts.success({ status: 200, data: { token: 'token', username: 'employee', expires_in: 3600 } });
    }
    if (endpoint === '/api/dingtalk/miniapp/bootstrap') return opts.success({ status: 200, data: {
      user: { username: 'employee' }, features: [], stations: [], perms: {}
    }});
    businessCalls++;
    throw Error('Unexpected business request: ' + endpoint);
  }
};
const api = require('../services/api');
const ui = require('../services/workspace');
let pageDefinition;
global.Page = value => { pageDefinition = value; };
require('../pages/home/index');
const page = Object.assign({}, pageDefinition, { data: { ...pageDefinition.data }, setData(update) { Object.assign(this.data, update); } });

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
  assert.strictEqual(page.data.username, 'employee');
  assert.strictEqual(businessCalls, 0);
  dd.corpId = 'other-corp';
  const previous = authCalls;
  await page.onShow();
  assert.strictEqual(page.data.authReady, false);
  assert.ok(page.data.authMessage.includes('组织'));
  assert.strictEqual(authCalls, previous, 'must not exchange a code for another enterprise');
  assert.strictEqual(stored, null);
  for (const tab of ['home','alerts','balance','channels','system']) {
    const markup = fs.readFileSync(path.join(__dirname,'../pages',tab,'index.axml'),'utf8');
    assert.ok(markup.includes('a:if="{{!authReady}}"') && markup.includes('a:if="{{authReady}}"'));
  }
  assert.ok(ui.authView({ reason: 'binding_pending' }).authMessage.includes('审批'));
  api.clearToken();
  console.log('Automatic auth entry, permission diagnostics, pending/blocked states and corporate scope tests passed');
}
run().catch(error => { console.error(error); process.exitCode = 1; });
