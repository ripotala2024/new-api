// Headless adapter for the official DingTalk OpenSDK. Never print raw SDK error objects:
// HTTP responses may contain temporary OSS credentials, auth tokens and signed URLs.
const path = require('path');

function safeError(error) {
  const message = String(error && error.message || '');
  const parts = [];
  const names = ['Error', 'TypeError', 'ReferenceError', 'SyntaxError', 'RangeError', 'AssertionError', 'AggregateError'];
  if (error && names.includes(error.name)) parts.push(error.name);
  const code = error && error.code;
  if (typeof code === 'string' && /^(?:ERR_[A-Z_]{2,40}|MODULE_NOT_FOUND|ENOENT|EACCES|ECONNRESET|ECONNREFUSED|ETIMEDOUT|EAI_AGAIN|ENOTFOUND|EPIPE|ENOSPC)$/.test(code)) parts.push('code=' + code);
  // DingTalk OpenAPI errors are formatted as [errcode]errmsg by the official SDK.
  const platformCode = message.match(/^\[(-?\d{1,9})\]/);
  if (platformCode) parts.push('platform_code=' + platformCode[1]);
  const status = error && error.response && error.response.status;
  if (Number.isInteger(status) && status >= 100 && status <= 599) parts.push('http_status=' + status);
  if (/cannot find module/i.test(message)) parts.push('missing_dependency');
  if (/openssl|digital envelope|ERR_OSSL/i.test(message)) parts.push('openssl_compatibility');
  if (/setRawMode|isTTY/i.test(message)) parts.push('interactive_terminal_required');
  if (/access.?token|unauthorized|forbidden|权限|凭证|授权/i.test(message)) parts.push('authorization_error');
  if (/timeout|overtime|超时/i.test(message)) parts.push('timeout');
  if (/download|下载/i.test(message)) parts.push('compiler_download_error');
  if (/build|compile|构建|编译/i.test(message)) parts.push('build_error');
  return parts.join(' ') || 'unknown_error';
}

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
  const { sdk } = require(modulePath);
  if (!sdk || typeof sdk.setConfig !== 'function') throw new Error('SDK configuration API unavailable');
  sdk.setConfig({ appKey: '', appSecret: '', accessToken: token, host: 'https://oapi.dingtalk.com' });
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
    console.log('SDK phase: preview');
    const result = await sdk.previewBuild({
      ...common,
      page, query, corpId,
      ignoreHttpReqPermission: false,
      ignoreWebViewDomainCheck: false,
      buildTarget: 'Preview'
    });
    // Published SDK versions differ in the result field name.
    const url = result && (result.previewUrl || result.result_url);
    if (typeof url !== 'string' || !/^(dingtalk:\/\/|https:\/\/)[^\s]+$/.test(url)) {
      throw new Error('preview returned no valid URL');
    }
    console.log('scheme: ' + url);
  } else if (operation === 'upload') {
    console.log('SDK phase: upload');
    const result = await sdk.miniUpload({ ...common, packageVersion: version });
    const uploaded = result && (result.packageVersion || result.version);
    if (typeof uploaded !== 'string' || !/^\d+\.\d+\.\d+(?:[-.][A-Za-z0-9.-]+)?$/.test(uploaded)) {
      throw new Error('upload returned no valid version');
    }
    console.log('本次上传版本号 ' + uploaded);
  } else {
    throw new Error('unsupported operation');
  }
}

main().catch(error => {
  process.stderr.write('SDK diagnostic: ' + safeError(error) + '\n');
  process.exitCode = 1;
});
