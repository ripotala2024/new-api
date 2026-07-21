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

import React, { useMemo } from 'react';
import { Modal, Table, Empty, Spin, Typography } from '@douyinfe/semi-ui';
import ErrorDetailLogs from './ErrorDetailLogs';

const { Text } = Typography;

// 错误码明细弹窗：展示某错误码（或流异常）按 IP 分组的错误数/成功数与 IP 归属地，
// 点击某行 IP 可行内展开该 IP 在此错误码下的逐条错误日志（含时间分布图）。
const ErrorDetailModal = ({
  showErrorDetailModal,
  setShowErrorDetailModal,
  errorDetailCode,
  errorDetailRows,
  errorDetailLoading,
  errorDetailLogsMap,
  loadErrorDetailLogs,
  t,
}) => {
  const rows = Array.isArray(errorDetailRows) ? errorDetailRows : [];
  const logsMap = errorDetailLogsMap || {};

  const codeLabel =
    errorDetailCode === 'stream_error' ? t('流异常') : errorDetailCode;

  const columns = useMemo(
    () => [
      {
        title: 'IP',
        dataIndex: 'ip',
        render: (v) => (
          <Text
            style={{
              fontFamily:
                'ui-monospace, SFMono-Regular, SF Mono, Menlo, Consolas, monospace',
            }}
          >
            {v || '-'}
          </Text>
        ),
      },
      {
        title: t('归属地'),
        dataIndex: 'region',
        render: (v) => v || <Text type='tertiary'>-</Text>,
      },
      {
        title: t('错误数'),
        dataIndex: 'error_count',
        align: 'right',
        render: (v) => (
          <Text style={{ color: 'var(--semi-color-danger)', fontWeight: 600 }}>
            {(Number(v) || 0).toLocaleString()}
          </Text>
        ),
      },
      {
        title: t('成功数'),
        dataIndex: 'success_count',
        align: 'right',
        render: (v) => (Number(v) || 0).toLocaleString(),
      },
      {
        title: t('错误占比'),
        align: 'right',
        // 错误占比 = 错误数 / (错误数 + 成功数)，分母为 0 显示占位符。
        render: (_, r) => {
          const err = Number(r.error_count) || 0;
          const denom = err + (Number(r.success_count) || 0);
          if (denom <= 0) return <Text type='tertiary'>--</Text>;
          return (
            <Text
              style={{ color: 'var(--semi-color-danger)', fontWeight: 600 }}
            >
              {((err / denom) * 100).toFixed(1)}%
            </Text>
          );
        },
      },
    ],
    [t],
  );

  return (
    <Modal
      title={t('错误码明细')}
      visible={showErrorDetailModal}
      onCancel={() => setShowErrorDetailModal(false)}
      footer={null}
      centered
      closable
      maskClosable
      width={720}
    >
      <div style={{ padding: '8px 20px 20px' }}>
        <div style={{ marginBottom: 10 }}>
          <Text type='tertiary' size='small'>
            {t('错误码')}: {codeLabel} ·{' '}
            {t('按 IP 分组，取错误数最多的前 50 项')}
          </Text>
        </div>
        {errorDetailLoading ? (
          <div style={{ textAlign: 'center', padding: '40px 0' }}>
            <Spin size='large' />
          </div>
        ) : rows.length === 0 ? (
          <Empty title={t('暂无数据')} style={{ padding: '40px 0' }} />
        ) : (
          <Table
            columns={columns}
            dataSource={rows}
            rowKey={(r) => r.ip || 'empty'}
            pagination={false}
            size='small'
            sticky
            expandRowByClick
            expandedRowRender={(record) => (
              <ErrorDetailLogs
                state={logsMap[record.ip]}
                t={t}
              />
            )}
            onExpand={(expanded, record) => {
              if (
                expanded &&
                record.ip &&
                !logsMap[record.ip] &&
                typeof loadErrorDetailLogs === 'function'
              ) {
                loadErrorDetailLogs(record.ip);
              }
            }}
          />
        )}
      </div>
    </Modal>
  );
};

export default ErrorDetailModal;
