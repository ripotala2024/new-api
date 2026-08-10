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

import React, { useEffect, useState } from 'react';
import { Button, Table, Tag, Toast, Typography, Card, Space, Progress } from '@douyinfe/semi-ui';
import { API } from '../../helpers';
import { IconPlay, IconTickCircle, IconAlertCircle, IconClock } from '@douyinfe/semi-icons';

const { Text, Title } = Typography;

const FrtMigrationSetting = () => {
  const [weeks, setWeeks] = useState([]);
  const [loading, setLoading] = useState(false);
  const [executing, setExecuting] = useState(false);
  const [runningWeekNo, setRunningWeekNo] = useState(-1);
  const [runningStatus, setRunningStatus] = useState('');
  const [runningProgress, setRunningProgress] = useState(0);

  const fetchWeeks = async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/admin/migration/frt-weeks');
      const { success, data } = res.data;
      if (success) {
        setWeeks(data);
      }
    } catch (error) {
      Toast.error('获取迁移列表失败: ' + error.message);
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

        if (runningWeekNo === -1 && executing) {
          // 执行完成，刷新列表
          setExecuting(false);
          fetchWeeks();
        }
      }
    } catch (error) {
      console.error('获取执行状态失败:', error);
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
      Toast.warning(`第 ${runningWeekNo} 周正在执行，请等待完成`);
      return;
    }

    try {
      const res = await API.post(`/api/admin/migration/frt-weeks/${weekNo}/execute`);
      const { success, message } = res.data;
      if (success) {
        Toast.success(message);
        setExecuting(true);
      } else {
        Toast.error(message);
      }
    } catch (error) {
      Toast.error('执行失败: ' + error.message);
    }
  };

  const getStatusTag = (status, weekNo) => {
    if (weekNo === runningWeekNo) {
      return <Tag color="blue" icon={<IconClock />}>执行中 {runningProgress}%</Tag>;
    }

    switch (status) {
      case 'completed':
        return <Tag color="green" icon={<IconTickCircle />}>已完成</Tag>;
      case 'running':
        return <Tag color="blue" icon={<IconClock />}>执行中</Tag>;
      case 'failed':
        return <Tag color="red" icon={<IconAlertCircle />}>失败</Tag>;
      case 'partial':
        return <Tag color="orange" icon={<IconAlertCircle />}>部分完成</Tag>;
      case 'no_data':
        return <Tag color="grey">无数据</Tag>;
      case 'pending':
      default:
        return <Tag>待执行</Tag>;
    }
  };

  const columns = [
    {
      title: '周次',
      dataIndex: 'weekNo',
      width: 80,
      render: (text) => <Text strong>第 {text} 周</Text>,
    },
    {
      title: '时间范围',
      dataIndex: 'weekStart',
      width: 200,
      render: (text, record) => (
        <Text>{record.weekStart} ~ {record.weekEnd}</Text>
      ),
    },
    {
      title: '记录数',
      dataIndex: 'recordCount',
      width: 120,
      render: (text) => <Text>{text.toLocaleString()} 条</Text>,
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 150,
      render: (text, record) => getStatusTag(text, record.weekNo),
    },
    {
      title: '操作',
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
            {weekNo === runningWeekNo ? '执行中' : '执行'}
          </Button>
        );
      },
    },
  ];

  const completedCount = weeks.filter(w => w.status === 'completed').length;
  const totalCount = weeks.length;
  const completionRate = totalCount > 0 ? (completedCount / totalCount * 100).toFixed(1) : 0;

  return (
    <div>
      <Title heading={3} style={{ marginBottom: 20 }}>
        FRT 数据迁移管理
      </Title>

      <Card style={{ marginBottom: 20 }}>
        <Space vertical align="start" spacing="medium" style={{ width: '100%' }}>
          <div>
            <Text strong>迁移说明：</Text>
            <Text type="tertiary" style={{ display: 'block', marginTop: 8 }}>
              本页面用于管理 FRT（首次响应时间）统计数据的性能优化迁移。
              每周的数据会单独回填到 frt_ms 物化列，并创建对应的索引。
              迁移完成后，FRT 统计查询性能将提升 3-7 倍。
            </Text>
          </div>

          <div style={{ width: '100%' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8 }}>
              <Text strong>整体进度：</Text>
              <Text>{completedCount} / {totalCount} 周</Text>
            </div>
            <Progress
              percent={completionRate}
              showInfo
              strokeWidth={16}
              aria-label="迁移进度"
            />
          </div>

          <div>
            <Text strong>注意事项：</Text>
            <ul style={{ marginTop: 8, paddingLeft: 20, color: 'var(--semi-color-text-2)' }}>
              <li>同一时间只能执行一个周的迁移任务</li>
              <li>每周迁移预计耗时 1-3 分钟，请耐心等待</li>
              <li>迁移过程使用 CONCURRENTLY 关键字，不会阻塞正常的数据写入</li>
              <li>已完成的周可以安全地重复执行（幂等操作）</li>
              <li>建议在业务低峰期执行迁移任务</li>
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
