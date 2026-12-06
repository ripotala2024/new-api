const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { spawnSync } = require('child_process');

if (process.platform === 'win32') {
  console.log('Release shell isolation test is exercised on Linux/macOS runners');
  process.exit(0);
}

const project = path.resolve(__dirname, '..');
const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'ops-ding-test-'));
const token = 'test-only-publish-token-do-not-package';
const fake = path.join(temp, 'ding');
const probe = path.join(temp, 'probe.json');
const entry = path.join(project, 'scripts', 'run-ding.js');
const fakeSource = '#!/usr/bin/env node\n' + String.raw`const assert = require('assert');
const fs = require('fs');
const path = require('path');
const args = process.argv.slice(2);
const root = process.cwd();
const token = args[args.indexOf('--token') + 1];
const config = JSON.parse(fs.readFileSync('ding.config.json', 'utf8'));
assert.ok(token && token.indexOf('test-only-publish-token') === 0);
assert.strictEqual(config.token, undefined);
assert.strictEqual(process.env.DINGTALK_API_TOKEN, undefined);
assert.ok(fs.existsSync('pages/home/index.js'));
assert.ok(fs.existsSync('services/api.js'));
assert.ok(!fs.existsSync('.env'));
assert.ok(!fs.existsSync('scripts'));
assert.ok(!fs.existsSync('tests'));
assert.ok(!fs.readFileSync('app.js', 'utf8').includes(token));
assert.ok(!fs.readFileSync('ding.config.json', 'utf8').includes(token));
assert.ok(fs.readFileSync('app.js', 'utf8').includes('https://ops.example.test'));
assert.ok(args.includes('--miniAppId'));
fs.writeFileSync(process.env.DING_TEST_PROBE, JSON.stringify({ root, command: args[0] }));
console.log('sensitive test log: ' + token);
if (process.env.DING_TEST_FAIL === '1') {
  console.log('构建失败');
} else if (args[0] === 'preview') {
  assert.ok(args.includes('pages/home/index'));
  console.log('scheme: dingtalk://dingtalkclient/action/test-preview');
} else {
  console.log('本次上传版本号 0.2.0');
}
`;

function invoke(command, fail) {
  const env = Object.assign({}, process.env, {
    PATH: temp + path.delimiter + process.env.PATH,
    DINGTALK_API_BASE_URL: 'https://ops.example.test',
    DINGTALK_CORP_ID: 'corp-for-test',
    DINGTALK_MINI_APP_ID: 'miniapp-for-test',
    DINGTALK_API_TOKEN: token,
    DINGTALK_APP_TYPE: 'mp',
    DINGTALK_VERSION: '0.2.0',
    DINGTALK_PREVIEW_PAGE: 'pages/home/index',
    DING_TEST_PROBE: probe,
    DING_TEST_FAIL: fail ? '1' : '0'
  });
  delete env.GITHUB_STEP_SUMMARY;
  delete env.DINGTALK_RELEASE_ENGINE;
  delete env.DINGTALK_SDK_MODULE;
  const result = spawnSync(process.execPath, [entry, command], { env, encoding: 'utf8', timeout: 15000 });
  const output = (result.stdout || '') + (result.stderr || '');
  assert.ok(!output.includes(token), 'publishing token must not be in wrapper output');
  assert.ok(fs.existsSync(probe), output || 'mock CLI was not invoked');
  const call = JSON.parse(fs.readFileSync(probe, 'utf8'));
  assert.strictEqual(call.command, command);
  assert.ok(!fs.existsSync(call.root), 'temporary release project must be cleaned');
  assert.strictEqual(result.status, fail ? 1 : 0, output);
  return output;
}

try {
  fs.writeFileSync(fake, fakeSource, { mode: 0o700 });
  const originalApp = fs.readFileSync(path.join(project, 'app.js'), 'utf8');
  assert.ok(invoke('preview', false).includes('Preview URL: dingtalk://'));
  assert.ok(invoke('upload', false).includes('Platform version: 0.2.0'));
  assert.ok(invoke('preview', true).includes('DingTalk release failed'));
  assert.strictEqual(fs.readFileSync(path.join(project, 'app.js'), 'utf8'), originalApp);
  console.log('DingTalk release isolation and fail-closed result checks passed');
} finally {
  fs.unlinkSync(fake);
  if (fs.existsSync(probe)) fs.unlinkSync(probe);
  fs.rmdirSync(temp);
}
