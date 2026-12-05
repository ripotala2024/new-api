const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { spawnSync } = require('child_process');
const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'ops-ding-sdk-test-'));
const stub = path.join(temp, 'sdk.js');
const token = 'test-only-publish-token-headless';
const entry = path.join(__dirname, '..', 'scripts', 'run-ding.js');

fs.writeFileSync(stub, `
const assert = require('assert');
const fs = require('fs');
module.exports.sdk = {
  setConfig(config) {
    assert.strictEqual(config.accessToken, 'test-only-publish-token-headless');
    assert.strictEqual(config.host, 'https://oapi.dingtalk.com');
    assert.strictEqual(process.env.DINGTALK_API_TOKEN, undefined);
    assert.ok(!process.argv.join(' ').includes(config.accessToken));
    assert.ok(!fs.readFileSync('ding.config.json','utf8').includes(config.accessToken));
    assert.ok(!fs.existsSync('tests'));
    assert.ok(fs.existsSync('pages/home/index.js'));
    console.log('sensitive fake response: ' + config.accessToken);
  },
  async previewBuild(options) {
    assert.strictEqual(options.page, 'pages/home/index');
    assert.strictEqual(options.buildTarget, 'Preview');
    assert.strictEqual(options.ignoreHttpReqPermission, false);
    assert.strictEqual(options.ignoreWebViewDomainCheck, false);
    assert.strictEqual(options.corpId, 'corp-test');
    if (process.env.SDK_TEST_FAIL === '1') throw new Error('[40014] invalid access token SECRET-DO-NOT-PRINT');
    return { previewUrl: 'dingtalk://dingtalkclient/action/test-preview' };
  },
  async miniUpload(options) {
    assert.strictEqual(options.packageVersion, '0.2.0');
    return { packageVersion: '0.2.0' };
  }
};
`);

function invoke(operation, fail) {
  const env = Object.assign({}, process.env, {
    DINGTALK_RELEASE_ENGINE: 'sdk',
    DINGTALK_SDK_MODULE: stub,
    DINGTALK_API_BASE_URL: 'https://ops.example.test',
    DINGTALK_CORP_ID: 'corp-test',
    DINGTALK_MINI_APP_ID: 'mini-test',
    DINGTALK_API_TOKEN: token,
    DINGTALK_VERSION: '0.2.0',
    DINGTALK_APP_TYPE: 'mp',
    SDK_TEST_FAIL: fail ? '1' : '0'
  });
  delete env.GITHUB_STEP_SUMMARY;
  const result = spawnSync(process.execPath, [entry, operation], { env, encoding: 'utf8', timeout: 15000 });
  const output = (result.stdout || '') + (result.stderr || '');
  assert.ok(!output.includes(token));
  assert.ok(!output.includes('SECRET-DO-NOT-PRINT'));
  assert.strictEqual(result.status, fail ? 1 : 0, output);
  return output;
}

try {
  const preview = invoke('preview', false);
  assert.ok(preview.includes('Preview URL: dingtalk://'));
  assert.ok(preview.includes('DingTalk SDK trace: sdk_init ok'));
  assert.ok(preview.includes('DingTalk SDK trace: preview ok'));
  const { safeTrace, safeDiagnostic, safeError, classifyRequest } = require('../scripts/sdk-trace');
  assert.strictEqual(safeTrace('SDK trace: network_debug http_503'), 'network_debug http_503');
  assert.strictEqual(safeTrace('SDK trace: arbitrary SECRET-DO-NOT-PRINT'), '');
  assert.strictEqual(safeDiagnostic('SDK diagnostic: Error SECRET-DO-NOT-PRINT'), '');
  assert.strictEqual(safeDiagnostic('SDK diagnostic: HTTPError http_status=503'), 'HTTPError http_status=503');
  assert.strictEqual(safeError(Object.assign(new Error('socket hang up SECRET-DO-NOT-PRINT'), { code: 'ECONNRESET' })), 'Error code=ECONNRESET network_reset');
  assert.strictEqual(classifyRequest({host:'hpmweb.alipay.com'}), 'network_debug');
  assert.strictEqual(classifyRequest({host:'private.example.test'}), '');
  assert.ok(invoke('upload', false).includes('Platform version: 0.2.0'));
  assert.ok(invoke('preview', true).includes('platform_code=40014'));
  console.log('Headless DingTalk SDK adapter and safe diagnostics checks passed');
} finally {
  fs.unlinkSync(stub);
  fs.rmdirSync(temp);
}
