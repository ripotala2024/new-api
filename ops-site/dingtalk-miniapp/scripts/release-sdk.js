// Headless adapter for the official DingTalk OpenSDK. Never print raw SDK error objects:
// HTTP responses may contain temporary OSS credentials, auth tokens and signed URLs.
const path = require('path');

const { phase, instrumentSDK, safeError } = require('./sdk-trace');
const { resolvePreview } = require('./preview-result');

async function main() {
  const [operation, page = 'pages/home/index', query = ''] = process.argv.slice(2);
  const modulePath = process.env.DINGTALK_SDK_MODULE;
  if (!modulePath || !path.isAbsolute(modulePath)) throw new Error('SDK module path missing');
  const token = process.env.DINGTALK_API_TOKEN;
  const miniAppId = process.env.DINGTALK_MINI_APP_ID;
  const corpId = process.env.DINGTALK_CORP_ID;
  const version = process.env.DINGTALK_VERSION;
  // Remove secrets from the environment before SDK subprocesses (compiler) are spawned.
  delete process.env.DINGTALK_API_TOKEN;
  delete process.env.DINGTALK_MINI_APP_ID;
  delete process.env.DINGTALK_CORP_ID;
  if (!token || !miniAppId || !corpId) throw new Error('authorization missing');
  phase('sdk_init', 'begin');
  let previewStatus = null;
  instrumentSDK(modulePath, {
    onPreviewStatus(info) { previewStatus = info; }
  });
  const { sdk } = require(modulePath);
  if (!sdk || typeof sdk.setConfig !== 'function') throw new Error('SDK configuration API unavailable');
  sdk.setConfig({ appKey: '', appSecret: '', accessToken: token, host: 'https://oapi.dingtalk.com' });
  phase('sdk_init', 'ok');
  const common = {
    project: process.cwd(),
    miniAppId,
    onProgressUpdate(info) {
      // Only known status values, never the SDK's raw data or cloud logs.
      const value = info && String(info.status);
      if (/^(success|building|failed|overtime|SUCCESS|BUILDING|FAILED|OVERTIME)$/i.test(value)) {
        console.log('SDK status: ' + value.toLowerCase());
      }
    }
  };
  if (operation === 'preview') {
    phase('preview', 'begin');
    const result = await sdk.previewBuild({
      ...common,
      page, query, corpId,
      ignoreHttpReqPermission: false,
      ignoreWebViewDomainCheck: false,
      buildTarget: 'Preview'
    });
    // The SDK resolves on "finished" even if the platform reports status 3/5.
    // Trust the actual API status and result_url rather than the SDK's success callback.
    const url = resolvePreview(result, previewStatus);
    phase('preview', 'ok');
    console.log('scheme: ' + url);
  } else if (operation === 'upload') {
    phase('upload', 'begin');
    const result = await sdk.miniUpload({ ...common, packageVersion: version });
    const uploaded = result && (result.packageVersion || result.version);
    if (typeof uploaded !== 'string' || !/^\d+\.\d+\.\d+(?:[-.][A-Za-z0-9.-]+)?$/.test(uploaded)) {
      throw new Error('upload returned no valid version');
    }
    phase('upload', 'ok');
    console.log('本次上传版本号 ' + uploaded);
  } else {
    throw new Error('unsupported operation');
  }
}

main().catch(error => {
  process.stderr.write('SDK diagnostic: ' + safeError(error) + '\n');
  process.exitCode = 1;
});
