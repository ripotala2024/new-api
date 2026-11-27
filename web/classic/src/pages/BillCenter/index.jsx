/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  Banner,
  Button,
  Empty,
  Input,
  Modal,
  Progress,
  Space,
  Spin,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { IconDownload, IconRefresh } from '@douyinfe/semi-icons';
import {
  IllustrationNoResult,
  IllustrationNoResultDark,
} from '@douyinfe/semi-illustrations';
import { API, showError, showSuccess } from '../../helpers';
import {
  billCoverageWarning,
  buildBillPayload,
  createBillExportClient,
  formatBeijingTime,
  includesCurrentBeijingMonth,
  isBillDate,
  isSafeBillDownloadUrl,
} from './billExport';

const { Text, Title } = Typography;

const ACTIVE_STATUSES = ['pending', 'running'];

const STATUS_COLOR = {
  pending: 'grey',
  running: 'blue',
  succeeded: 'green',
  failed: 'red',
  canceled: 'orange',
};

const FILE_KIND_ORDER = {
  summary: 0,
  detail: 1,
  archive: 2,
  manifest: 3,
  readme: 4,
};

function responseData(error) {
  return error?.response?.data && typeof error.response.data === 'object'
    ? error.response.data
    : null;
}

function apiErrorMessage(error, fallback) {
  const data = responseData(error);
  if (typeof data?.message === 'string' && data.message.trim()) {
    return data.message;
  }
  if (typeof error?.message === 'string' && error.message.trim()) {
    return error.message;
  }
  return fallback;
}

function formatBytes(bytes) {
  const value = Number(bytes);
  if (!Number.isFinite(value) || value < 0) return '-';
  if (value < 1024) return `${value} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let size = value / 1024;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${size >= 10 ? size.toFixed(1) : size.toFixed(2)} ${units[unit]}`;
}

function progressPercent(bill) {
  const total = Number(bill?.total_days) || 0;
  const completed = Number(bill?.days_completed) || 0;
  if (total <= 0) return bill?.status === 'succeeded' ? 100 : 0;
  return Math.max(0, Math.min(100, Math.round((completed / total) * 100)));
}

function compareBills(left, right) {
  const created =
    (Number(right?.created_at) || 0) - (Number(left?.created_at) || 0);
  if (created !== 0) return created;
  return String(right?.id || '').localeCompare(String(left?.id || ''));
}

function BillCenter() {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const selectedId = searchParams.get('id') || '';
  const selectedIdRef = useRef(selectedId);
  selectedIdRef.current = selectedId;
  const billApi = useMemo(() => createBillExportClient(API), [API]);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [actingId, setActingId] = useState('');
  const [partialExport, setPartialExport] = useState(null);
  const [enabled, setEnabled] = useState(null);
  const [unavailableReason, setUnavailableReason] = useState('');
  const [source, setSource] = useState('');
  const [startDate, setStartDate] = useState('');
  const [endDate, setEndDate] = useState('');
  const [userId, setUserId] = useState('');
  const [tokenId, setTokenId] = useState('');
  const [group, setGroup] = useState('');
  const [bills, setBills] = useState([]);
  const [selected, setSelected] = useState(null);
  const [listError, setListError] = useState('');
  const [detailError, setDetailError] = useState('');
  const [detailLoading, setDetailLoading] = useState(false);
  const defaultsApplied = useRef(false);
  const listVersion = useRef(0);
  const detailVersion = useRef(0);

  const statusText = useMemo(
    () => ({
      pending: t('等待中'),
      running: t('处理中'),
      succeeded: t('已完成'),
      failed: t('失败'),
      canceled: t('已取消'),
    }),
    [t],
  );
  const phaseText = useMemo(
    () => ({
      pending: t('等待中'),
      checking: t('检查条件'),
      extracting: t('提取快照'),
      generating: t('生成文件'),
      validating: t('校验结果'),
      packaging: t('打包文件'),
      completed: t('已完成'),
    }),
    [t],
  );
  const kindText = useMemo(
    () => ({
      summary: t('汇总'),
      detail: t('按日明细'),
      archive: t('整包'),
      manifest: t('清单'),
      readme: t('说明'),
    }),
    [t],
  );

  const loadList = useCallback(
    async ({ silent = false } = {}) => {
      const version = ++listVersion.current;
      if (!silent) setLoading(true);
      try {
        const res = await billApi.list();
        if (version !== listVersion.current) return;
        const { success, message, data } = res.data || {};
        if (!success || !data)
          throw new Error(message || t('加载账单任务失败'));
        setEnabled(data.enabled === true);
        setUnavailableReason(data.unavailable_reason || '');
        setSource(data.source || '');
        setBills(
          Array.isArray(data.items) ? [...data.items].sort(compareBills) : [],
        );
        setListError('');
        if (!defaultsApplied.current) {
          setStartDate(isBillDate(data.start_date) ? data.start_date : '');
          setEndDate(isBillDate(data.end_date) ? data.end_date : '');
          defaultsApplied.current = true;
        }
      } catch (error) {
        if (version !== listVersion.current) return;
        if (error?.response?.status === 401) showError(error);
        else setListError(apiErrorMessage(error, t('加载账单任务失败')));
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [billApi, t],
  );

  const replaceBill = useCallback((bill) => {
    if (!bill?.id) return;
    setBills((current) => {
      const next = current.some((item) => item.id === bill.id)
        ? current.map((item) => (item.id === bill.id ? bill : item))
        : [bill, ...current];
      return [...next].sort(compareBills);
    });
    if (selectedIdRef.current === bill.id) setSelected(bill);
  }, []);

  const refreshBill = useCallback(
    async (id, { silent = true } = {}) => {
      if (!id) return;
      const version = ++detailVersion.current;
      if (!silent) setDetailLoading(true);
      try {
        const res = await billApi.get(id);
        if (version !== detailVersion.current || selectedIdRef.current !== id)
          return;
        const { success, message, data } = res.data || {};
        if (!success || !data?.id)
          throw new Error(message || t('刷新账单任务失败'));
        replaceBill(data);
        setDetailError('');
      } catch (error) {
        if (version !== detailVersion.current || selectedIdRef.current !== id)
          return;
        if (error?.response?.status === 401) showError(error);
        else setDetailError(apiErrorMessage(error, t('刷新账单任务失败')));
      } finally {
        if (!silent) setDetailLoading(false);
      }
    },
    [billApi, replaceBill, t],
  );

  useEffect(() => {
    loadList();
    return () => {
      listVersion.current += 1;
    };
  }, [loadList]);

  useEffect(() => {
    if (!selectedId && bills.length) {
      selectedIdRef.current = bills[0].id;
      setSearchParams({ id: bills[0].id }, { replace: true });
    }
  }, [selectedId, bills, setSearchParams]);

  useEffect(() => {
    setSelected(null);
    setDetailError('');
    if (selectedId) refreshBill(selectedId, { silent: false });
    return () => {
      detailVersion.current += 1;
    };
  }, [selectedId, refreshBill]);

  const hasActiveBill =
    bills.some((item) => ACTIVE_STATUSES.includes(item.status)) ||
    ACTIVE_STATUSES.includes(selected?.status);

  useEffect(() => {
    if (!hasActiveBill) return undefined;
    let stopped = false;
    let timer;
    const poll = async () => {
      if (document.visibilityState !== 'hidden') {
        await Promise.all([
          loadList({ silent: true }),
          selectedId ? refreshBill(selectedId) : Promise.resolve(),
        ]);
      }
      if (!stopped) timer = window.setTimeout(poll, 5000);
    };
    timer = window.setTimeout(poll, 5000);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [hasActiveBill, loadList, refreshBill, selectedId]);

  const promptForPartialExport = (error, submit) => {
    const warning = billCoverageWarning(error);
    if (!warning) return false;
    setPartialExport({ warning, submit });
    return true;
  };

  const createBill = () => {
    const built = buildBillPayload({
      startDate,
      endDate,
      userId,
      tokenId,
      group,
    });
    if (built.error) {
      showError(
        built.error === 'date'
          ? t('请选择完整且有效的日期范围')
          : built.error === 'user_id'
            ? t('用户 ID 必须是正整数')
            : t('令牌 ID 必须是正整数'),
      );
      return;
    }
    void submitBill(built.payload);
  };

  const submitBill = async (payload) => {
    setSubmitting(true);
    try {
      const res = await billApi.create(payload);
      const { success, message, data } = res.data || {};
      if (!success || !data?.id)
        throw new Error(message || t('创建账单任务失败'));
      replaceBill(data);
      setSearchParams({ id: data.id }, { replace: true });
      showSuccess(
        res.status === 200
          ? t('已复用相同条件的完成账单')
          : t('账单任务已创建'),
      );
    } catch (error) {
      if (promptForPartialExport(error, (confirm_retained_from) =>
        submitBill({ ...payload, confirm_retained_from }),
      )) return;
      const data = responseData(error);
      if (error?.response?.status === 409 && data?.data?.id) {
        replaceBill(data.data);
        setSearchParams({ id: data.data.id }, { replace: true });
      }
      showError(
        error?.response?.status === 401
          ? error
          : apiErrorMessage(error, t('创建账单任务失败')),
      );
    } finally {
      setSubmitting(false);
    }
  };

  const runAction = async (bill, action, confirmRetainedFrom) => {
    if (!bill?.id || actingId) return;
    setActingId(`${bill.id}:${action}`);
    try {
      const res = await billApi.action(bill.id, action, confirmRetainedFrom);
      const { success, message, data } = res.data || {};
      if (!success || !data?.id) throw new Error(message || t('账单操作失败'));
      replaceBill(data);
      setSearchParams({ id: data.id }, { replace: true });
      showSuccess(
        action === 'cancel'
          ? t('已请求取消账单任务')
          : action === 'retry'
            ? t('已重新提交账单任务')
            : t('已创建新的账单版本'),
      );
    } catch (error) {
      if (promptForPartialExport(error, (retainedFrom) =>
        runAction(bill, action, retainedFrom),
      )) return;
      showError(
        error?.response?.status === 401
          ? error
          : apiErrorMessage(error, t('账单操作失败')),
      );
    } finally {
      setActingId('');
    }
  };

  const confirmRegenerate = (bill) => {
    Modal.confirm({
      title: t('重新生成账单'),
      content: t('重新生成会创建新版本，不会覆盖当前版本。'),
      okText: t('重新生成'),
      cancelText: t('取消'),
      onOk: () => runAction(bill, 'regenerate'),
    });
  };

  const downloadFile = async (bill, file) => {
    if (!bill?.id || !file?.id) return;
    const key = `${bill.id}:download:${file.id}`;
    setActingId(key);
    try {
      const res = await billApi.ticket(bill.id, file.id);
      const url = res.data?.data?.url;
      if (
        !res.data?.success ||
        !isSafeBillDownloadUrl(url, window.location.origin)
      ) {
        throw new Error(res.data?.message || t('获取下载地址失败'));
      }
      window.location.assign(url);
    } catch (error) {
      showError(apiErrorMessage(error, t('获取下载地址失败')));
    } finally {
      setActingId('');
    }
  };

  const files = [
    ...(Array.isArray(selected?.files) ? selected.files : []),
  ].sort((left, right) => {
    const kind =
      (FILE_KIND_ORDER[left.kind] ?? 9) - (FILE_KIND_ORDER[right.kind] ?? 9);
    if (kind !== 0) return kind;
    const date = String(left.date || '').localeCompare(
      String(right.date || ''),
    );
    if (date !== 0) return date;
    return (Number(left.part) || 0) - (Number(right.part) || 0);
  });
  const isFileDownloadDisabled = (file) => {
    const expiresAt = Number(file.expires_at);
    return (
      selected?.expired ||
      !file.id ||
      (expiresAt > 0 && expiresAt * 1000 <= Date.now())
    );
  };
  const archive =
    selected?.status === 'succeeded' && selected.id === selectedId
      ? files.find(
          (file) => file.kind === 'archive' && !isFileDownloadDisabled(file),
        )
      : null;
  const built = buildBillPayload({
    startDate,
    endDate,
    userId,
    tokenId,
    group,
  });
  const showOpenPeriod = includesCurrentBeijingMonth(startDate, endDate);
  const creationDisabled =
    enabled !== true || submitting || Boolean(built.error);

  return (
    <div className='mt-[60px] px-2 pb-6'>
      <Modal
        visible={partialExport !== null}
        title={t('账期数据可能不完整')}
        okText={t('仍然导出')}
        cancelText={t('返回')}
        onCancel={() => setPartialExport(null)}
        onOk={() => {
          if (!partialExport) return;
          setPartialExport(null);
          void partialExport.submit(partialExport.warning.retained_from);
        }}
      >
        {partialExport && t('账期内早于北京时间 {{time}} 的流水可能已被清理。确认后保留原账期，仅导出当前仍保留的流水。', {
          time: formatBeijingTime(partialExport.warning.incomplete_before),
        })}
      </Modal>
      <div className='mb-3 flex flex-col gap-2 md:flex-row md:items-end md:justify-between'>
        <div>
          <Title heading={4} style={{ margin: 0 }}>
            {t('账单中心')}
          </Title>
          <Text type='tertiary' size='small'>
            {t('按北京时间自然日创建账单，开始和结束日期都会包含在账期内。')}
          </Text>
        </div>
        <Space>
          {source ? (
            <Tag color='blue'>
              {t('数据源')}: {source}
            </Tag>
          ) : null}
          <Button
            icon={<IconRefresh />}
            loading={loading}
            onClick={() => {
              loadList();
              if (selectedId) refreshBill(selectedId, { silent: false });
            }}
          >
            {t('刷新')}
          </Button>
        </Space>
      </div>

      {enabled === false ? (
        <Banner
          type='warning'
          closeIcon={null}
          className='mb-3'
          description={
            unavailableReason ||
            t('当前不能创建新账单，仍可查看历史任务并下载未过期文件。')
          }
        />
      ) : null}

      <div
        className='mb-3 rounded-2xl border p-4'
        style={{ borderColor: 'var(--semi-color-border)' }}
      >
        <div className='grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-6'>
          <div>
            <Text strong size='small'>
              {t('开始日期')}
            </Text>
            <Input
              className='mt-1'
              type='date'
              value={startDate}
              onChange={(value) => setStartDate(value)}
              aria-label={t('开始日期')}
            />
          </div>
          <div>
            <Text strong size='small'>
              {t('结束日期')}
            </Text>
            <Input
              className='mt-1'
              type='date'
              value={endDate}
              onChange={(value) => setEndDate(value)}
              aria-label={t('结束日期')}
            />
          </div>
          <div>
            <Text strong size='small'>
              {t('用户 ID')}
            </Text>
            <Input
              className='mt-1'
              value={userId}
              showClear
              placeholder={t('可选')}
              onChange={setUserId}
            />
          </div>
          <div>
            <Text strong size='small'>
              {t('令牌 ID')}
            </Text>
            <Input
              className='mt-1'
              value={tokenId}
              showClear
              placeholder={t('可选')}
              onChange={setTokenId}
            />
          </div>
          <div>
            <Text strong size='small'>
              {t('分组')}
            </Text>
            <Input
              className='mt-1'
              value={group}
              showClear
              placeholder={t('可选')}
              onChange={setGroup}
            />
          </div>
          <div className='flex items-end'>
            <Button
              theme='solid'
              type='primary'
              block
              loading={submitting}
              disabled={creationDisabled}
              onClick={createBill}
            >
              {t('创建账单')}
            </Button>
          </div>
        </div>
        <div className='mt-2 flex flex-col gap-1'>
          {built.error && (startDate || endDate || userId || tokenId) ? (
            <Text type='danger' size='small'>
              {built.error === 'date'
                ? t('请选择完整且有效的日期范围')
                : built.error === 'user_id'
                  ? t('用户 ID 必须是正整数')
                  : t('令牌 ID 必须是正整数')}
            </Text>
          ) : null}
          {showOpenPeriod ? (
            <Text type='warning' size='small'>
              {t('所选范围包含当前北京时间月份，该账期尚未结账。')}
            </Text>
          ) : null}
          <Text type='tertiary' size='small'>
            {t(
              '相同条件会复用已有结果；已有其他活动账单时，不同条件会返回冲突。',
            )}
          </Text>
        </div>
      </div>

      <div className='grid grid-cols-1 gap-3 xl:grid-cols-[360px_minmax(0,1fr)]'>
        <div
          className='rounded-2xl border p-3'
          style={{ borderColor: 'var(--semi-color-border)' }}
        >
          <div className='mb-2 flex items-center justify-between'>
            <Text strong>{t('历史账单')}</Text>
            <Tag>{bills.length}</Tag>
          </div>
          <Spin spinning={loading && bills.length === 0}>
            {bills.length === 0 && !loading ? (
              <Empty
                image={
                  <IllustrationNoResult style={{ width: 120, height: 120 }} />
                }
                darkModeImage={
                  <IllustrationNoResultDark
                    style={{ width: 120, height: 120 }}
                  />
                }
                description={listError || t('暂无账单任务')}
              />
            ) : (
              <div className='flex max-h-[680px] flex-col gap-2 overflow-auto'>
                {bills.map((bill) => {
                  const active = bill.id === selectedId;
                  return (
                    <button
                      key={bill.id}
                      type='button'
                      className='rounded-xl border p-3 text-left transition-colors'
                      style={{
                        borderColor: active
                          ? 'var(--semi-color-primary)'
                          : 'var(--semi-color-border)',
                        background: active
                          ? 'var(--semi-color-primary-light-default)'
                          : 'transparent',
                      }}
                      onClick={() =>
                        setSearchParams({ id: bill.id }, { replace: true })
                      }
                    >
                      <div className='mb-1 flex items-center justify-between gap-2'>
                        <Text strong ellipsis>
                          {bill.start_date} ~ {bill.end_date}
                        </Text>
                        <Tag
                          size='small'
                          color={STATUS_COLOR[bill.status] || 'grey'}
                        >
                          {statusText[bill.status] || bill.status}
                        </Tag>
                      </div>
                      <Text type='tertiary' size='small' ellipsis>
                        {bill.user_id
                          ? `${t('用户')} ${bill.user_id}`
                          : t('全部用户')}
                        {' · '}
                        {bill.token_id
                          ? `${t('令牌')} ${bill.token_id}`
                          : t('全部令牌')}
                        {bill.group ? ` · ${bill.group}` : ''}
                      </Text>
                      <div className='mt-2'>
                        <Progress
                          percent={progressPercent(bill)}
                          aria-label={t('进度')}
                          stroke={
                            bill.status === 'failed'
                              ? 'var(--semi-color-danger)'
                              : 'var(--semi-color-primary)'
                          }
                        />
                      </div>
                    </button>
                  );
                })}
              </div>
            )}
          </Spin>
        </div>

        <div
          className='rounded-2xl border p-4'
          style={{ borderColor: 'var(--semi-color-border)' }}
        >
          {detailError ? (
            <Banner
              type='danger'
              closeIcon={null}
              className='mb-3'
              description={detailError}
            />
          ) : null}
          {!selected ? (
            <Spin spinning={detailLoading}>
              <Empty description={t('选择一个账单查看进度和文件')} />
            </Spin>
          ) : (
            <>
              {selected.incomplete_before > 0 && (
                <Banner
                  type='warning'
                  closeIcon={null}
                  className='mb-3'
                  description={t('数据可能不完整：北京时间 {{time}} 之前的流水可能缺失，本账单仅包含当前保留的流水。', {
                    time: formatBeijingTime(selected.incomplete_before),
                  })}
                />
              )}
              <div className='mb-3 flex flex-col gap-2 lg:flex-row lg:items-start lg:justify-between'>
                <div>
                  <Space wrap>
                    <Title heading={5} style={{ margin: 0 }}>
                      {selected.start_date} ~ {selected.end_date}
                    </Title>
                    <Tag color={STATUS_COLOR[selected.status] || 'grey'}>
                      {statusText[selected.status] || selected.status}
                    </Tag>
                    <Tag>{phaseText[selected.phase] || selected.phase}</Tag>
                    <Tag color='white'>
                      {t('版本')} {selected.version}
                    </Tag>
                    {selected.open_period ? (
                      <Tag color='orange'>{t('未结账期')}</Tag>
                    ) : null}
                    {selected.expired ? (
                      <Tag color='red'>{t('文件已过期')}</Tag>
                    ) : null}
                    {selected.cancel_requested ? (
                      <Tag color='orange'>{t('取消已请求')}</Tag>
                    ) : null}
                  </Space>
                  <div className='mt-1'>
                    <Text type='tertiary' size='small'>
                      {t('创建于')} {formatBeijingTime(selected.created_at)}
                      {selected.snapshot_at
                        ? ` · ${t('快照于')} ${formatBeijingTime(selected.snapshot_at)}`
                        : ''}
                    </Text>
                  </div>
                </div>
                <Space wrap>
                  <Button
                    icon={<IconRefresh />}
                    loading={actingId === `${selected.id}:refresh`}
                    onClick={() => refreshBill(selected.id, { silent: false })}
                  >
                    {t('刷新')}
                  </Button>
                  {ACTIVE_STATUSES.includes(selected.status) ? (
                    <Button
                      type='danger'
                      loading={actingId === `${selected.id}:cancel`}
                      disabled={selected.cancel_requested}
                      onClick={() => runAction(selected, 'cancel')}
                    >
                      {t('取消')}
                    </Button>
                  ) : null}
                  {selected.status === 'failed' ||
                  selected.status === 'canceled' ? (
                    <Button
                      loading={actingId === `${selected.id}:retry`}
                      disabled={!enabled}
                      onClick={() => runAction(selected, 'retry')}
                    >
                      {t('重试')}
                    </Button>
                  ) : null}
                  {selected.status === 'succeeded' ? (
                    <Button
                      loading={actingId === `${selected.id}:regenerate`}
                      disabled={!enabled}
                      onClick={() => confirmRegenerate(selected)}
                    >
                      {t('重新生成')}
                    </Button>
                  ) : null}
                </Space>
              </div>

              <div className='mb-3 grid grid-cols-2 gap-2 md:grid-cols-4'>
                <div
                  className='rounded-xl p-3'
                  style={{ background: 'var(--semi-color-fill-0)' }}
                >
                  <Text type='tertiary' size='small'>
                    {t('进度')}
                  </Text>
                  <div>
                    <Text strong>
                      {selected.days_completed || 0} /{' '}
                      {selected.total_days || 0} {t('天')}
                    </Text>
                  </div>
                </div>
                <div
                  className='rounded-xl p-3'
                  style={{ background: 'var(--semi-color-fill-0)' }}
                >
                  <Text type='tertiary' size='small'>
                    {t('当前日期')}
                  </Text>
                  <div>
                    <Text strong>{selected.current_date || '-'}</Text>
                  </div>
                </div>
                <div
                  className='rounded-xl p-3'
                  style={{ background: 'var(--semi-color-fill-0)' }}
                >
                  <Text type='tertiary' size='small'>
                    {t('已处理行数')}
                  </Text>
                  <div>
                    <Text strong>
                      {Number(selected.rows_processed || 0).toLocaleString()}
                    </Text>
                  </div>
                </div>
                <div
                  className='rounded-xl p-3'
                  style={{ background: 'var(--semi-color-fill-0)' }}
                >
                  <Text type='tertiary' size='small'>
                    {t('范围')}
                  </Text>
                  <div>
                    <Text strong ellipsis>
                      {selected.user_id || t('全部用户')} /{' '}
                      {selected.token_id || t('全部令牌')}
                      {selected.group ? ` / ${selected.group}` : ''}
                    </Text>
                  </div>
                </div>
              </div>

              <Progress
                percent={progressPercent(selected)}
                aria-label={t('进度')}
                stroke={
                  selected.status === 'failed'
                    ? 'var(--semi-color-danger)'
                    : 'var(--semi-color-primary)'
                }
              />

              {selected.error ? (
                <Banner
                  type='danger'
                  closeIcon={null}
                  className='mt-3'
                  description={selected.error}
                />
              ) : null}
              {selected.expired ? (
                <Banner
                  type='warning'
                  closeIcon={null}
                  className='mt-3'
                  description={t('账单文件已超过保留期，不能继续下载。')}
                />
              ) : null}

              <div className='mt-4'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <Text strong>{t('文件')}</Text>
                  {archive ? (
                    <Button
                      type='primary'
                      theme='solid'
                      icon={<IconDownload />}
                      disabled={Boolean(actingId)}
                      loading={
                        actingId === `${selected.id}:download:${archive.id}`
                      }
                      onClick={() => downloadFile(selected, archive)}
                    >
                      {t('下载整包')}
                    </Button>
                  ) : null}
                </div>
                {files.length === 0 ? (
                  <Empty className='mt-3' description={t('文件尚未生成')} />
                ) : (
                  <div className='mt-2 flex flex-col gap-2'>
                    {files.map((file) => {
                      const downloadDisabled = isFileDownloadDisabled(file);
                      return (
                        <div
                          key={file.id || file.name}
                          className='flex flex-col gap-2 rounded-xl border p-3 md:flex-row md:items-center md:justify-between'
                          style={{ borderColor: 'var(--semi-color-border)' }}
                        >
                          <div className='min-w-0'>
                            <Space wrap>
                              <Tag size='small'>
                                {kindText[file.kind] || file.kind}
                              </Tag>
                              <Text strong ellipsis>
                                {file.name}
                              </Text>
                            </Space>
                            <div>
                              <Text type='tertiary' size='small'>
                                {file.date || t('全部日期')}
                                {file.part
                                  ? ` · ${t('分片')} ${file.part}`
                                  : ''}
                                {Number.isFinite(Number(file.rows))
                                  ? ` · ${Number(file.rows).toLocaleString()} ${t('行')}`
                                  : ''}
                                {` · ${formatBytes(file.bytes)}`}
                                {file.expires_at
                                  ? ` · ${t('到期')} ${formatBeijingTime(file.expires_at)}`
                                  : ''}
                              </Text>
                            </div>
                          </div>
                          <Button
                            icon={<IconDownload />}
                            disabled={downloadDisabled}
                            loading={
                              actingId === `${selected.id}:download:${file.id}`
                            }
                            onClick={() => downloadFile(selected, file)}
                          >
                            {t('下载')}
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

export default BillCenter;
