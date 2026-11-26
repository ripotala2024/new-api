import assert from 'node:assert/strict';
import {
  billCoverageWarning,
  buildBillPayload,
  createBillExportClient,
  formatBeijingTime,
  includesCurrentBeijingMonth,
  isBillDate,
  isSafeBillDownloadUrl,
} from './billExport.js';

assert.equal(isBillDate('2026-02-28'), true);
assert.equal(isBillDate('2026-02-29'), false);
assert.equal(isBillDate('2026-13-01'), false);

const built = buildBillPayload({
  startDate: '2026-10-01',
  endDate: '2026-10-31',
  userId: '12',
  tokenId: '',
  group: ' vip ',
});
assert.deepEqual(built.payload, {
  start_date: '2026-10-01',
  end_date: '2026-10-31',
  user_id: 12,
  group: 'vip',
});
assert.equal(
  buildBillPayload({ startDate: '2026-10-31', endDate: '2026-10-01' }).error,
  'date',
);
assert.equal(
  buildBillPayload({ startDate: '2026-10-01', endDate: '2026-10-31', userId: '0' }).error,
  'user_id',
);

const now = new Date('2026-11-25T02:00:00Z');
assert.equal(includesCurrentBeijingMonth('2026-11-01', '2026-11-25', now), true);
assert.equal(includesCurrentBeijingMonth('2026-10-01', '2026-10-31', now), false);
assert.equal(includesCurrentBeijingMonth('2026-10-31', '2026-11-01', now), true);
assert.equal(formatBeijingTime(1764000000), '2025-11-25 00:00:00');
assert.equal(isSafeBillDownloadUrl('/api/bill/download/abc.def', 'http://localhost:3000'), true);
assert.equal(isSafeBillDownloadUrl('https://evil.example/file', 'http://localhost:3000'), false);
assert.equal(isSafeBillDownloadUrl('//evil.example/file', 'http://localhost:3000'), false);

const calls = [];
const client = createBillExportClient({
  get: (url, config) => {
    calls.push(['get', url, config]);
    return url === '/api/bill/exports' ? 'list' : 'get';
  },
  post: (url, body, config) => {
    calls.push(['post', url, body, config]);
    if (url === '/api/bill/exports') return 'create';
    if (url.endsWith('/retry')) return 'retry';
    if (url.endsWith('/download-ticket')) return 'ticket';
    return 'post';
  },
});
assert.equal(client.list(), 'list');
assert.equal(client.get('a/b'), 'get');
assert.equal(client.create({ start_date: '2026-11-01' }), 'create');
assert.equal(client.action('a/b', 'retry'), 'retry');
assert.equal(client.ticket('a/b', 'file/1'), 'ticket');
assert.throws(() => client.action('a', 'download'), /Invalid bill action/);
assert.deepEqual(calls.map((call) => [call[0], call[1], call[2]]), [
  ['get', '/api/bill/exports', { skipErrorHandler: true }],
  ['get', '/api/bill/exports/a%2Fb', { skipErrorHandler: true }],
  ['post', '/api/bill/exports', { start_date: '2026-11-01' }],
  ['post', '/api/bill/exports/a%2Fb/retry', undefined],
  ['post', '/api/bill/exports/a%2Fb/download-ticket', { file_id: 'file/1' }],
]);

const gap = { retained_from: 1752000000, incomplete_before: 1751990000 };
assert.deepEqual(
  billCoverageWarning({ response: { status: 409, data: { code: 'bill_partial_confirmation_required', data: gap } } }),
  gap,
);
assert.equal(billCoverageWarning({ response: { status: 409, data: {} } }), null);
assert.equal(client.action('a/b', 'retry', gap.retained_from), 'retry');
assert.deepEqual(calls.at(-1)?.slice(0, 3), [
  'post',
  '/api/bill/exports/a%2Fb/retry',
  { confirm_retained_from: gap.retained_from },
]);

console.log('bill export contract checks passed');
