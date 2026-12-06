const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { spawnSync } = require('child_process');
const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'ops-ding-sdk-test-'));
const stub = path.join(temp, 'sdk.js');
const apiStub = path.join(temp, 'openapi.js');
const token = 'test-only-publish-token-headless';
const entry = path.join(__dirname, '..', 'scripts', 'run-ding.js');

fs.writeFileSync(apiStub, `
class OpenAPI {
  async getPreviewBuildStatus() {
    switch (process.env.SDK_TEST_RESULT) {
      case 'failed': return { status: '3', finished: true, result_url: '' };
      case 'timeout': return { status: 5, finished: true };
      case 'missing': return { status: '2', finished: true };
      case 'invalid': return { status: '2', finished: true, result_url: 'javascript:alert(1)' };
      case 'unfinished': return { status: '1', finished: false };
      case 'encoded': return { status: '2', finished: true, result_url: encodeURIComponent('dingtalk://dingtalkclient/action/test-preview?x=a%20b') };
      default: return { status: '2', finished: true, result_url: 'dingtalk://dingtalkclient/action/test-preview' };
    }
  }
}
module.exports = { OpenAPI };
`);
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
    const { OpenAPI } = require('./openapi');
    await new OpenAPI().getPreviewBuildStatus();
    // Model the old SDK losing the raw result URL even on a completed request.
    return { previewUrl: process.env.SDK_TEST_RESULT === 'unfinished' || process.env.SDK_TEST_RESULT === 'failed' ? 'dingtalk://dingtalkclient/action/misleading' : '' };
  },
  async miniUpload(options) {
    assert.strictEqual(options.packageVersion, '0.2.0');
    return { packageVersion: '0.2.0' };
  }
};
`);

function invoke(operation, fail, variant = '') {
  const env = Object.assign({}, process.env, {
    DINGTALK_RELEASE_ENGINE: 'sdk',
    DINGTALK_SDK_MODULE: stub,
    DINGTALK_API_BASE_URL: 'https://ops.example.test',
    DINGTALK_CORP_ID: 'corp-test',
    DINGTALK_MINI_APP_ID: 'mini-test',
    DINGTALK_API_TOKEN: token,
    DINGTALK_VERSION: '0.2.0',
    DINGTALK_APP_TYPE: 'mp',
    SDK_TEST_FAIL: fail && !variant ? '1' : '0',
    SDK_TEST_RESULT: variant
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
  assert.ok(preview.includes('preview_status=2 preview_finished=true preview_link=valid'));
  assert.ok(invoke('preview', false, 'encoded').includes('test-preview?x=a%20b'));
  assert.ok(invoke('preview', true, 'failed').includes('cloud_preview_failed'));
  assert.ok(invoke('preview', true, 'timeout').includes('cloud_preview_timeout'));
  assert.ok(invoke('preview', true, 'missing').includes('preview_url_missing'));
  assert.ok(invoke('preview', true, 'invalid').includes('cloud_preview_invalid_link'));
  assert.ok(invoke('preview', true, 'unfinished').includes('cloud_preview_unfinished'));
  const { normalizePreviewURL, resultURL } = require('../scripts/preview-result');
  assert.strictEqual(normalizePreviewURL('https://user:pass@example.test/'), '');
  assert.strictEqual(normalizePreviewURL('dingtalk://other/action/x'), '');
  assert.strictEqual(normalizePreviewURL(' dingtalk://dingtalkclient/action/test-preview '), 'dingtalk://dingtalkclient/action/test-preview');
  assert.strictEqual(resultURL({ result: { resultUrl: 'https://applink.dingtalk.com/action/open_mini_app' } }), 'https://applink.dingtalk.com/action/open_mini_app');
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
  fs.unlinkSync(apiStub);
  fs.rmdirSync(temp);
}
