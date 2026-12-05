// Strictly structural diagnostics for the official SDK. No URLs, request headers,
// bodies, cloud responses, stack traces, OSS credentials or application secrets.
const path = require('path');
const fs = require('fs');
const { statusInfo, previewDiagnostic } = require('./preview-result');
const phases = new Set([
  'preview', 'upload', 'sdk_init', 'compiler_init', 'compiler_pack', 'compiler_build',
  'api_init', 'api_accesskey', 'api_upload', 'api_preview_create', 'api_preview_status',
  'api_build_create', 'api_build_status',
  'network_debug', 'network_compiler', 'network_dingtalk', 'network_oss'
]);
const seen = new Set();
function phase(name, status) {
  if (!phases.has(name) || !/^(?:begin|ok|failed|http_[1-5]\d\d)$/.test(status)) return;
  const line = name + ' ' + status;
  if (seen.has(line)) return;
  seen.add(line);
  process.stderr.write('SDK trace: ' + line + '\n');
}

function wrap(target, key, name, transform) {
  if (!target || typeof target[key] !== 'function') return false;
  const original = target[key];
  target[key] = async function (...args) {
    phase(name, 'begin');
    try {
      const result = await original.apply(this, args);
      const value = transform ? transform(result) : result;
      phase(name, 'ok');
      return value;
    } catch (error) {
      phase(name, 'failed');
      throw error;
    }
  };
  return true;
}

function sdkDist(modulePath) {
  return path.dirname(require.resolve(modulePath));
}

function loadSDKPart(modulePath, relativePath) {
  const entry = path.join(sdkDist(modulePath), relativePath);
  if (!fs.existsSync(entry)) return null;
  return require(entry);
}

function classifyRequest(request) {
  const host = String(request && (request.host || request.getHeader && request.getHeader('host')) || '').toLowerCase().replace(/:\d+$/, '');
  if (host === 'hpmweb.alipay.com' || host === 'openchannel.alipay.com') return 'network_debug';
  if (host === 'gw.alipayobjects.com') return 'network_compiler';
  if (host === 'oapi.dingtalk.com' || host === 'api.dingtalk.com') return 'network_dingtalk';
  if (host.endsWith('.aliyuncs.com')) return 'network_oss';
  return '';
}

function instrumentNetwork() {
  // Node 20 is the release runner. Missing channels must not alter SDK behavior.
  try {
    const dc = require('diagnostics_channel');
    const errorMonitor = require('events').errorMonitor;
    dc.channel('http.client.request.start').subscribe(message => {
      try {
        const request = message.request;
        const name = classifyRequest(request);
        if (!name) return;
        phase(name, 'begin');
        if (errorMonitor) request.once(errorMonitor, () => phase(name, 'failed'));
      } catch (_) {}
    });
    dc.channel('http.client.response.finish').subscribe(message => {
      try {
        const name = classifyRequest(message.request);
        if (name && message.response) phase(name, 'http_' + message.response.statusCode);
      } catch (_) {}
    });
  } catch (_) {}
}

function instrumentSDK(modulePath, observer = {}) {
  instrumentNetwork();
  const api = loadSDKPart(modulePath, 'openapi.js');
  if (api && api.OpenAPI) {
    const methods = {
      init: 'api_init',
      getUploadAccessKey: 'api_accesskey',
      upload: 'api_upload',
      createPreviewBuildTask: 'api_preview_create',
      getPreviewBuildStatus: 'api_preview_status',
      createBuildTask: 'api_build_create',
      getBuildStatus: 'api_build_status'
    };
    for (const [method, name] of Object.entries(methods)) {
      if (method === 'getPreviewBuildStatus') {
        wrap(api.OpenAPI.prototype, method, name, value => {
          const info = statusInfo(value);
          if (observer.onPreviewStatus) observer.onPreviewStatus(info);
          const line = previewDiagnostic(info);
          if (!seen.has(line)) {
            seen.add(line);
            process.stderr.write('SDK diagnostic: ' + line + '\n');
          }
          return value;
        });
      } else {
        wrap(api.OpenAPI.prototype, method, name);
      }
    }
  }
  const compiler = loadSDKPart(modulePath, 'utils/getCompiler.js');
  wrap(compiler, 'getCompiler', 'compiler_init', instance => {
    wrap(instance, 'runPackSource', 'compiler_pack');
    wrap(instance, 'runLocalBuild', 'compiler_build');
    return instance;
  });
}

function safeError(error) {
  const message = String(error && error.message || '');
  const parts = [];
  const names = ['Error', 'TypeError', 'ReferenceError', 'SyntaxError', 'RangeError', 'AssertionError',
    'AggregateError', 'RequestError', 'TimeoutError', 'HTTPError', 'AxiosError'];
  if (error && names.includes(error.name)) parts.push(error.name);
  const code = error && error.code;
  if (typeof code === 'string' && /^(?:ERR_[A-Z_]{2,40}|MODULE_NOT_FOUND|ENOENT|EACCES|ECONNRESET|ECONNREFUSED|ECONNABORTED|ETIMEDOUT|EAI_AGAIN|ENOTFOUND|EPIPE|ENOSPC)$/.test(code)) parts.push('code=' + code);
  const platformCode = message.match(/^\[(-?\d{1,9})\]/);
  if (platformCode) parts.push('platform_code=' + platformCode[1]);
  const status = error && (error.statusCode || error.status || error.response && (error.response.status || error.response.statusCode));
  if (Number.isInteger(status) && status >= 100 && status <= 599) parts.push('http_status=' + status);
  const hints = [
    [/cannot find module/i, 'missing_dependency'],
    [/openssl|digital envelope|ERR_OSSL/i, 'openssl_compatibility'],
    [/setRawMode|isTTY/i, 'interactive_terminal_required'],
    [/access.?token|unauthorized|forbidden|权限|凭证|授权/i, 'authorization_error'],
    [/timeout|timed out|overtime|超时/i, 'timeout'],
    [/socket hang up|connection reset|ECONNRESET/i, 'network_reset'],
    [/certificate|self.signed|unable to verify/i, 'certificate_error'],
    [/getaddrinfo|ENOTFOUND|EAI_AGAIN/i, 'network_dns'],
    [/download|下载/i, 'compiler_download_error'],
    [/spawn|exec format|shared librar|GLIBC|ELF/i, 'compiler_process_error'],
    [/build|compile|构建|编译/i, 'build_error'],
    [/preview returned no valid URL/i, 'preview_url_missing'],
    [/^cloud_preview_failed$/, 'cloud_preview_failed'],
    [/^cloud_preview_timeout$/, 'cloud_preview_timeout'],
    [/^cloud_preview_unfinished$/, 'cloud_preview_unfinished'],
    [/^cloud_preview_invalid_link$/, 'cloud_preview_invalid_link'],
    [/upload returned no valid version/i, 'upload_version_missing']
  ];
  for (const [pattern, hint] of hints) if (pattern.test(message)) parts.push(hint);
  // Public SDK file identifiers only; do not expose arbitrary stack strings or paths.
  const stack = String(error && error.stack || '');
  const frame = stack.match(/dingtalk-miniapp-opensdk[\\/]dist[\\/](?:task[\\/](?:PreviewBuildTasK|BuildTask|TaskBase)|utils[\\/](?:getCompiler|downloadTinyCli|download)|openapi|index)\.js:(\d{1,5}):\d+/i);
  if (frame) {
    const name = frame[0].match(/(?:PreviewBuildTasK|BuildTask|TaskBase|getCompiler|downloadTinyCli|download|openapi|index)\.js/i);
    if (name) parts.push('sdk_frame=' + name[0].toLowerCase() + ':' + frame[1]);
  }
  return parts.join(' ') || 'unknown_error';
}

function safeDiagnostic(line) {
  const value = line.replace(/^SDK diagnostic: /, '');
  if (line === value) return '';
  const allowed = /^(?:Error|TypeError|ReferenceError|SyntaxError|RangeError|AssertionError|AggregateError|RequestError|TimeoutError|HTTPError|AxiosError|unknown_error|code=(?:ERR_[A-Z_]{2,40}|MODULE_NOT_FOUND|ENOENT|EACCES|ECONNRESET|ECONNREFUSED|ECONNABORTED|ETIMEDOUT|EAI_AGAIN|ENOTFOUND|EPIPE|ENOSPC)|platform_code=-?\d{1,9}|http_status=[1-5]\d{2}|sdk_frame=(?:previewbuildtask|buildtask|taskbase|getcompiler|downloadtinycli|download|openapi|index)\.js:\d{1,5}|missing_dependency|openssl_compatibility|interactive_terminal_required|authorization_error|timeout|network_reset|certificate_error|network_dns|compiler_download_error|compiler_process_error|build_error|preview_url_missing|upload_version_missing|cloud_preview_failed|cloud_preview_timeout|cloud_preview_unfinished|cloud_preview_invalid_link|preview_status=(?:0|1|2|3|5|unknown)|preview_finished=(?:true|false)|preview_link=(?:valid|invalid|missing))$/;
  return value.split(' ').every(part => allowed.test(part)) ? value : '';
}

function safeTrace(line) {
  const match = line.match(/^SDK trace: ([a-z_]+) (begin|ok|failed|http_[1-5]\d\d)$/);
  return match && phases.has(match[1]) ? match[1] + ' ' + match[2] : '';
}

module.exports = { phase, wrap, instrumentSDK, loadSDKPart, safeError, safeDiagnostic, safeTrace, classifyRequest };
