// DingTalk's preview status endpoint reports finished, status and result_url.
// The older OpenSDK resolves on finished alone; that also includes failed builds.
// Never invent a preview link or treat a completed HTTP request as a successful cloud build.
const STATUS = new Set(['0', '1', '2', '3', '5']);

function normalizePreviewURL(raw) {
  if (typeof raw !== 'string') return '';
  let value = raw.trim();
  // Some clients transport the entire scheme URI percent encoded or JSON quoted.
  // Unwrap at most once and never decode an already valid URI's individual query values.
  if (/^"(?:dingtalk|https)/i.test(value)) {
    try { value = JSON.parse(value); } catch (_) { return ''; }
    if (typeof value !== 'string') return '';
    value = value.trim();
  }
  if (/^(?:dingtalk|https)%3a%2f%2f/i.test(value)) {
    try { value = decodeURIComponent(value); } catch (_) { return ''; }
  }
  if (!/^(?:dingtalk|https):\/\/[^\s\x00-\x1f\x7f]+$/i.test(value) || value.length > 16384) return '';
  try {
    const parsed = new URL(value);
    if (!parsed.hostname || parsed.username || parsed.password) return '';
    if (parsed.protocol === 'dingtalk:' && parsed.hostname !== 'dingtalkclient') return '';
    return value;
  } catch (_) { return ''; }
}

function resultURL(value) {
  if (typeof value === 'string') return normalizePreviewURL(value);
  if (!value || typeof value !== 'object') return '';
  for (const obj of [value, value.result, value.data]) {
    if (!obj || typeof obj !== 'object') continue;
    for (const field of ['result_url', 'previewUrl', 'resultUrl', 'preview_url', 'scheme']) {
      const url = normalizePreviewURL(obj[field]);
      if (url) return url;
    }
  }
  return '';
}

function statusInfo(result) {
  const obj = result && typeof result === 'object' && result.result &&
    typeof result.result === 'object' ? result.result : result;
  if (!obj || typeof obj !== 'object') return { status: 'unknown', finished: false, url: '', urlState: 'missing' };
  const rawStatus = String(obj.status ?? '');
  const status = STATUS.has(rawStatus) ? rawStatus : 'unknown';
  const finished = obj.finished === true || obj.finished === 'true';
  const url = resultURL(obj);
  const hasURL = ['result_url', 'previewUrl', 'resultUrl', 'preview_url', 'scheme'].some(key =>
    typeof obj[key] === 'string' && obj[key].trim() !== '');
  return { status, finished, url, urlState: url ? 'valid' : hasURL ? 'invalid' : 'missing' };
}

function previewDiagnostic(info) {
  // All values below are fixed strings, not arbitrary platform response fields.
  return 'preview_status=' + info.status + ' preview_finished=' + info.finished + ' preview_link=' + info.urlState;
}

function terminalError(info) {
  if (!info) return '';
  if (info.status === '3') return 'cloud_preview_failed';
  if (info.status === '5') return 'cloud_preview_timeout';
  return '';
}

function resolvePreview(result, info) {
  const error = terminalError(info);
  if (error) throw new Error(error);
  // An explicit unfinished or non-success platform status must never be overridden by an SDK URL.
  if (info && (info.status === '0' || info.status === '1' || !info.finished)) {
    throw new Error('cloud_preview_unfinished');
  }
  const direct = info && info.url;
  const url = direct || resultURL(result);
  if (!url) {
    if (info && info.urlState === 'invalid') throw new Error('cloud_preview_invalid_link');
    throw new Error('preview returned no valid URL');
  }
  return url;
}

module.exports = { normalizePreviewURL, resultURL, statusInfo, previewDiagnostic, terminalError, resolvePreview };
