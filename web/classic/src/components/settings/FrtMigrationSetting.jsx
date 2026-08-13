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

import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Table,
  Tag,
  Toast,
  Typography,
  Card,
  Space,
  Progress,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API } from '../../helpers';
import { IconPlay, IconTickCircle, IconAlertCircle, IconClock } from '@douyinfe/semi-icons';

const { Text, Title } = Typography;

const FrtMigrationSetting = () => {
  const { t } = useTranslation();
  const [weeks, setWeeks] = useState([]);
  const [loading, setLoading] = useState(false);
  const [executing, setExecuting] = useState(false);
  const [runningWeekNo, setRunningWeekNo] = useState(-1);
  const [runningStatus, setRunningStatus] = useState('');
  const [runningProgress, setRunningProgress] = useState(0);
  const [unsupportedReason, setUnsupportedReason] = useState('');

  // 轮询回调在 interval 里被捕获，直接读 executing 会拿到注册时的旧值，
  // 导致任务结束后不刷新列表。用 ref 保证读到最新值。
  const executingRef = useRef(false);
  useEffect(() => {
    executingRef.current = executing;
  }, [executing]);

  const fetchWeeks = async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/admin/migration/frt-weeks');
      const { success, message, data } = res.data;
      if (success) {
        setWeeks(Array.isArray(data) ? data : []);
        setUnsupportedReason('');
      } else {
        // 非 PG 日志库等前置拒绝走这里，必须让运维看到原因而不是空白表格。
        setWeeks([]);
        setUnsupportedReason(message || t('无法获取迁移列表'));
      }
    } catch (error) {
      Toast.error(t('获取迁移列表失败') + ': ' + error.message);
    } finally {
      setLoading(false);
    }
  };

  const fetchStatus = async () => {
    try {
      const res = await API.get('/api/admin/migration/frt-weeks/status');
      const { success, runningWeekNo, status, progress } = res.data;
      if (success) {
        setRunningWeekNo(runningWeekNo);
        setRunningStatus(status);
        setRunningProgress(progress);

        // 用 ref 读最新值，避免闭包捕获注册时的旧 executing。
        if (runningWeekNo === -1 && executingRef.current) {
          setExecuting(false);
          fetchWeeks();
        }
      }
    } catch (error) {
      console.error(t('获取执行状态失败') + ':', error);
    }
  };

  useEffect(() => {
    fetchWeeks();
  }, []);

  useEffect(() => {
    let interval;
    if (executing || runningWeekNo !== -1) {
      interval = setInterval(fetchStatus, 2000); // 每2秒轮询一次
    }
    return () => {
      if (interval) clearInterval(interval);
    };
  }, [executing, runningWeekNo]);

  const handleExecute = async (weekNo) => {
    if (runningWeekNo !== -1) {
      Toast.warning(t('第 {{weekNo}} 周正在执行，请等待完成', { weekNo: runningWeekNo }));
      return;
    }

    try {
      const res = await API.post(`/api/admin/migration/frt-weeks/${weekNo}/execute`);
      const { success, message } = res.data;
      if (success) {
        Toast.success(message || t('已开始执行'));
        setExecuting(true);
      } else {
        Toast.error(message || t('执行失败'));
      }
    } catch (error) {
      Toast.error(t('执行失败') + ': ' + error.message);
    }
  };

  const getStatusTag = (status, weekNo) => {
    if (weekNo === runningWeekNo) {
      return (
        <Tag color="blue" icon={<IconClock />}>
          {t('执行中')} {runningProgress}%
        </Tag>
      );
    }

    switch (status) {
      case 'completed':
        return (
          <Tag color="green" icon={<IconTickCircle />}>
            {t('已完成')}
          </Tag>
        );
      case 'running':
        return (
          <Tag color="blue" icon={<IconClock />}>
            {t('执行中')}
          </Tag>
        );
      case 'failed':
        return (
          <Tag color="red" icon={<IconAlertCircle />}>
            {t('失败')}
          </Tag>
        );
      case 'partial':
        return (
          <Tag color="orange" icon={<IconAlertCircle />}>
            {t('部分完成')}
          </Tag>
        );
      case 'no_data':
        return <Tag color="grey">{t('无数据')}</Tag>;
      case 'pending':
      default:
        return <Tag>{t('待执行')}</Tag>;
    }
  };

  const columns = [
    {
      title: t('周次'),
      dataIndex: 'weekNo',
      width: 80,
      render: (text) => <Text strong>{t('第 {{weekNo}} 周', { weekNo: text })}</Text>,
    },
    {
      title: t('时间范围'),
      dataIndex: 'weekStart',
      width: 200,
      render: (text, record) => (
        <Text>
          {record.weekStart} ~ {record.weekEnd}
        </Text>
      ),
    },
    {
      title: t('记录数'),
      dataIndex: 'recordCount',
      width: 120,
      render: (text) => <Text>{text.toLocaleString()} {t('条')}</Text>,
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 150,
      render: (text, record) => getStatusTag(text, record.weekNo),
    },
    {
      title: t('操作'),
      dataIndex: 'weekNo',
      width: 120,
      render: (weekNo, record) => {
        const isDisabled =
          record.status === 'completed' ||
          record.status === 'no_data' ||
          runningWeekNo !== -1;

        return (
          <Button
            theme="solid"
            type="primary"
            size="small"
            icon={<IconPlay />}
            disabled={isDisabled}
            loading={weekNo === runningWeekNo}
            onClick={() => handleExecute(weekNo)}
          >
            {weekNo === runningWeekNo ? t('执行中') : t('执行')}
          </Button>
        );
      },
    },
  ];

  const completedCount = weeks.filter((w) => w.status === 'completed').length;
  const totalCount = weeks.length;
  // Progress 的 percent 需要 number，toFixed 会返回字符串。
  const completionRate =
    totalCount > 0 ? Number(((completedCount / totalCount) * 100).toFixed(1)) : 0;

  return (
    <div>
      <Title heading={3} style={{ marginBottom: 20 }}>
        {t('FRT 数据迁移管理')}
      </Title>

      {unsupportedReason && (
        <Banner
          type="warning"
          closeIcon={null}
          description={unsupportedReason}
          style={{ marginBottom: 20 }}
        />
      )}

      <Card style={{ marginBottom: 20 }}>
        <Space vertical align="start" spacing="medium" style={{ width: '100%' }}>
          <div>
            <Text strong>{t('迁移说明')}：</Text>
            <Text type="tertiary" style={{ display: 'block', marginTop: 8 }}>
              {t(
                '本页面用于管理日志统计的性能优化迁移。每周的数据会回填到 frt_ms（首次响应时间）与 stream_error（流异常）两个物化列，并创建对应的索引。统计查询只读取物化列，不再解析 other JSON，因此某周未迁移完成前，该周的首字与流异常统计会漏数。',
              )}
            </Text>
          </div>

          <div style={{ width: '100%' }}>
            <div
              style={{
                display: 'flex',
                justifyContent: 'space-between',
                marginBottom: 8,
              }}
            >
              <Text strong>{t('整体进度')}：</Text>
              <Text>
                {completedCount} / {totalCount} {t('周')}
              </Text>
            </div>
            <Progress
              percent={completionRate}
              showInfo
              strokeWidth={16}
              aria-label={t('迁移进度')}
            />
          </div>

          <div>
            <Text strong>{t('注意事项')}：</Text>
            <ul
              style={{
                marginTop: 8,
                paddingLeft: 20,
                color: 'var(--semi-color-text-2)',
              }}
            >
              <li>{t('仅支持 PostgreSQL 日志库')}</li>
              <li>{t('同一时间只能执行一个周的迁移任务')}</li>
              <li>{t('每周迁移预计耗时 1-3 分钟，请耐心等待')}</li>
              <li>{t('迁移过程使用 CONCURRENTLY 关键字，不会阻塞正常的数据写入')}</li>
              <li>{t('已完成的周可以安全地重复执行（幂等操作）')}</li>
              <li>{t('建议在业务低峰期执行迁移任务')}</li>
            </ul>
          </div>
        </Space>
      </Card>

      <Card>
        <Table
          columns={columns}
          dataSource={weeks}
          loading={loading}
          pagination={false}
          rowKey="weekNo"
        />
      </Card>
    </div>
  );
};

export default FrtMigrationSetting;
