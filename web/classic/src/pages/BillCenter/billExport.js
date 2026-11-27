const BASE_URL = '/api/bill/exports';
const DATE_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/;

export function createBillExportClient(api) {
  const config = { skipErrorHandler: true };
  return {
    list: () => api.get(BASE_URL, config),
    get: (id) => api.get(`${BASE_URL}/${encodeURIComponent(id)}`, config),
    create: (payload) => api.post(BASE_URL, payload, config),
    action: (id, action, confirmRetainedFrom) => {
      if (!['cancel', 'retry', 'regenerate'].includes(action)) {
        throw new Error('Invalid bill action');
      }
      return api.post(
        `${BASE_URL}/${encodeURIComponent(id)}/${action}`,
        confirmRetainedFrom ? { confirm_retained_from: confirmRetainedFrom } : undefined,
        config,
      );
    },
    ticket: (id, fileId) =>
      api.post(
        `${BASE_URL}/${encodeURIComponent(id)}/download-ticket`,
        { file_id: fileId },
        config,
      ),
  };
}

export function billCoverageWarning(error) {
  const response = error?.response;
  const warning = response?.data?.data;
  if (
    response?.status !== 409 ||
    response?.data?.code !== 'bill_partial_confirmation_required' ||
    !Number.isSafeInteger(warning?.retained_from) || warning.retained_from <= 0 ||
    !Number.isSafeInteger(warning?.incomplete_before) || warning.incomplete_before <= 0
  ) return null;
  return warning;
}

export function isBillDate(value) {
  const match = DATE_PATTERN.exec(value || '');
  if (!match || Number(match[1]) === 0) return false;
  const date = new Date(0);
  date.setUTCFullYear(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  return (
    date.getUTCFullYear() === Number(match[1]) &&
    date.getUTCMonth() === Number(match[2]) - 1 &&
    date.getUTCDate() === Number(match[3])
  );
}

export function buildBillPayload({
  startDate,
  endDate,
  userId,
  tokenId,
  group,
}) {
  if (!isBillDate(startDate) || !isBillDate(endDate) || startDate > endDate) {
    return { error: 'date' };
  }
  const payload = { start_date: startDate, end_date: endDate };
  for (const [key, value] of [
    ['user_id', userId],
    ['token_id', tokenId],
  ]) {
    const text = String(value ?? '').trim();
    if (!text) continue;
    const parsed = Number(text);
    if (!/^[1-9]\d*$/.test(text) || !Number.isSafeInteger(parsed)) {
      return { error: key };
    }
    payload[key] = parsed;
  }
  if (group?.trim()) payload.group = group.trim();
  return { payload };
}

export function includesCurrentBeijingMonth(start, end, now = new Date()) {
  if (!isBillDate(start) || !isBillDate(end) || start > end) return false;
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
  }).formatToParts(now);
  const year = parts.find((part) => part.type === 'year')?.value;
  const month = parts.find((part) => part.type === 'month')?.value;
  const current = `${year}-${month}`;
  return start.slice(0, 7) <= current && end.slice(0, 7) >= current;
}

export function formatBeijingTime(seconds) {
  if (!Number.isFinite(Number(seconds)) || Number(seconds) <= 0) return '-';
  const date = new Date(Number(seconds) * 1000);
  if (Number.isNaN(date.getTime())) return '-';
  return new Intl.DateTimeFormat('sv-SE', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  }).format(date);
}

export function isSafeBillDownloadUrl(url, origin) {
  if (
    typeof url !== 'string' ||
    !url.startsWith('/') ||
    url.startsWith('//') ||
    /[\\\x00-\x1f\x7f]/.test(url)
  ) {
    return false;
  }
  try {
    return new URL(url, origin).origin === origin;
  } catch {
    return false;
  }
}
