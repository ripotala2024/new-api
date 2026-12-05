// Credential-free smoke test of the real pinned SDK compiler and source packaging.
// This does not call DingTalk authorization, upload a package or create a cloud task.
const fs = require('fs');
const os = require('os');
const path = require('path');
const { stageRuntime } = require('./release-ding');
const { phase, instrumentSDK, loadSDKPart, safeError } = require('./sdk-trace');

async function main() {
  const modulePath = process.env.DINGTALK_SDK_MODULE;
  if (!modulePath || !path.isAbsolute(modulePath)) throw new Error('SDK module path missing');
  for (const key of ['DINGTALK_API_TOKEN', 'DINGTALK_CORP_ID', 'DINGTALK_MINI_APP_ID', 'DINGTALK_API_BASE_URL']) delete process.env[key];
  const root = path.resolve(__dirname, '..');
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ops-ding-pack-'));
  try {
    const source = path.join(tmp, 'source');
    const output = path.join(tmp, 'output');
    fs.mkdirSync(source);
    fs.mkdirSync(output);
    const app = fs.readFileSync(path.join(root, 'app.js.template'), 'utf8')
      .replace('__DINGTALK_API_BASE_URL__', JSON.stringify('https://example.invalid'))
      .replace('__DINGTALK_CORP_ID__', JSON.stringify('corp-smoke-test'));
    stageRuntime(root, source, app);
    phase('sdk_init', 'begin');
    instrumentSDK(modulePath);
    const compilerModule = loadSDKPart(modulePath, 'utils/getCompiler.js');
    if (!compilerModule || typeof compilerModule.getCompiler !== 'function') throw new Error('compiler SDK module missing');
    phase('sdk_init', 'ok');
    const compiler = await compilerModule.getCompiler();
    const result = await compiler.runPackSource({ input: source, output, fileName: 'dist' });
    if (!result || !result.zipFile || fs.statSync(result.zipFile).size <= 0) throw new Error('compiler did not return a source package');
    console.log('Official compiler source package verified: ' + fs.statSync(result.zipFile).size + ' bytes');
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}
main().catch(error => {
  process.stderr.write('SDK diagnostic: ' + safeError(error) + '\n');
  process.exitCode = 1;
});
