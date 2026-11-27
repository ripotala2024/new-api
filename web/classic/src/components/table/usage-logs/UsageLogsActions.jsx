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

import React, { useState } from 'react';
import { Tag, Space, Skeleton, Button } from '@douyinfe/semi-ui';
import { IconChevronDown, IconChevronUp } from '@douyinfe/semi-icons';
import { renderQuota } from '../../../helpers';
import CompactModeToggle from '../../common/ui/CompactModeToggle';
import LogStatCards from './LogStatCards';
import { useMinimumLoadingTime } from '../../../hooks/common/useMinimumLoadingTime';
import { SHOW_LOG_STAT } from '../../../hooks/usage-logs/useUsageLogsData';

const LogsActions = ({
  stat,
  loadingStat,
  showStat,
  compactMode,
  setCompactMode,
  onErrorCodeClick,
  t,
}) => {
  const showSkeleton = useMinimumLoadingTime(loadingStat);
  const needSkeleton = !showStat || showSkeleton;
  // 三卡详细统计默认收起，不持久化。
  const [showCards, setShowCards] = useState(false);

  // 用时(秒)：直接保留 1 位小数。
  const fmtSec = (v) => `${(Number(v) || 0).toFixed(1)}s`;
  // 首字(毫秒)：与列表列口径一致，转秒后保留 1 位小数。
  const fmtFrt = (ms) => `${((Number(ms) || 0) / 1000).toFixed(1)}s`;

  const placeholder = (
    <Space>
      <Skeleton.Title style={{ width: 108, height: 21, borderRadius: 6 }} />
      <Skeleton.Title style={{ width: 65, height: 21, borderRadius: 6 }} />
      <Skeleton.Title style={{ width: 64, height: 21, borderRadius: 6 }} />
    </Space>
  );

  if (!SHOW_LOG_STAT) {
    return (
      <div className='flex justify-end items-center w-full'>
        <CompactModeToggle
          compactMode={compactMode}
          setCompactMode={setCompactMode}
          t={t}
        />
      </div>
    );
  }

  return (
   <div className='flex flex-col gap-2 w-full'>
    <div className='flex flex-col md:flex-row justify-between items-start md:items-center gap-2 w-full'>
      <Skeleton loading={needSkeleton} active placeholder={placeholder}>
        <Space>
          <Tag
            color='blue'
            style={{
              fontWeight: 500,
              boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
              padding: 13,
            }}
            className='!rounded-lg'
          >
            {t('消耗额度')}: {renderQuota(stat.quota)}
          </Tag>
          <Tag
            color='pink'
            style={{
              fontWeight: 500,
              boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
              padding: 13,
            }}
            className='!rounded-lg'
          >
            RPM: {stat.rpm}
          </Tag>
          <Tag
            color='white'
            style={{
              border: 'none',
              boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
              fontWeight: 500,
              padding: 13,
            }}
            className='!rounded-lg'
          >
            TPM: {stat.tpm}
          </Tag>
          <Tag
            color='cyan'
            style={{
              fontWeight: 500,
              boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
              padding: 13,
            }}
            className='!rounded-lg'
          >
            {t('用时')}: {t('平均')} {fmtSec(stat.use_time_avg)} / {t('最小')}{' '}
            {fmtSec(stat.use_time_min)} / {t('最大')} {fmtSec(stat.use_time_max)}
          </Tag>
          <Tag
            color='purple'
            style={{
              fontWeight: 500,
              boxShadow: '0 2px 8px rgba(0, 0, 0, 0.1)',
              padding: 13,
            }}
            className='!rounded-lg'
          >
            {t('首字')}: {t('平均')} {fmtFrt(stat.frt_avg)} / {t('最小')}{' '}
            {fmtFrt(stat.frt_min)} / {t('最大')} {fmtFrt(stat.frt_max)}
          </Tag>
        </Space>
      </Skeleton>

      <Space>
        <Button
          size='small'
          theme='light'
          type='tertiary'
          icon={showCards ? <IconChevronUp /> : <IconChevronDown />}
          onClick={() => setShowCards((v) => !v)}
        >
          {showCards ? t('收起详细') : t('详细统计')}
        </Button>
        <CompactModeToggle
          compactMode={compactMode}
          setCompactMode={setCompactMode}
          t={t}
        />
      </Space>
    </div>

    {showCards && !needSkeleton && (
      <LogStatCards stat={stat} t={t} fmtSec={fmtSec} fmtFrt={fmtFrt} onErrorCodeClick={onErrorCodeClick} />
    )}
   </div>
  );
};

export default LogsActions;
