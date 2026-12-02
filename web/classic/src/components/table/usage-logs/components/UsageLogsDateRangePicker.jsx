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

import React, { useRef } from 'react';
import dayjs from 'dayjs';
import {
  Button,
  DatePicker,
  Input,
  useFormApi,
  useFormState,
} from '@douyinfe/semi-ui';
import { IconCalendarClock } from '@douyinfe/semi-icons';

import {
  USAGE_LOG_DATE_RANGE_PRESETS,
  resolveUsageLogDateRange,
} from '../../../../constants/console.constants';

// 使用日志的时间筛选，需放在 Form 内。时间范围存放在表单的 dateRange，选中的预设存放在
// dateRangePreset。点预设立即生效；手动修改时间需点确定，确定后退出预设。
const UsageLogsDateRangePicker = ({ t }) => {
  const formApi = useFormApi();
  const { values } = useFormState();
  const pickerRef = useRef(null);
  const dateRange = values.dateRange || [];
  const activePreset = USAGE_LOG_DATE_RANGE_PRESETS.find(
    (preset) => preset.key === values.dateRangePreset,
  );

  const applyPreset = (presetKey) => {
    formApi.setValue('dateRangePreset', presetKey);
    formApi.setValue('dateRange', resolveUsageLogDateRange(presetKey));
    pickerRef.current?.close();
  };

  const handleConfirm = (dates) => {
    // 未改动时间就点确定时保留预设，避免滚动窗口被固定成绝对时间。
    const unchanged =
      dates.length === dateRange.length &&
      dates.every((date, index) =>
        dayjs(date).isSame(dateRange[index], 'second'),
      );
    if (unchanged) {
      return;
    }
    formApi.setValue('dateRangePreset', null);
    formApi.setValue('dateRange', dates);
  };

  const [startTime = '', endTime = ''] = dateRange.map((date) =>
    dayjs(date).format('YYYY-MM-DD HH:mm:ss'),
  );

  return (
    <DatePicker
      // 用不受控模式：受控时开启 needConfirm，在日历上点选的日期不会显示到面板内的输入框。
      // 表单里的时间被预设、确定或查询更新后，用 key 重建组件以载入新值。
      key={dateRange.map((date) => dayjs(date).valueOf()).join('~')}
      ref={pickerRef}
      className='w-full'
      type='dateTimeRange'
      defaultValue={dateRange}
      needConfirm
      insetInput
      // insetInput 默认让面板盖住输入框（leftTopOver），这里保持原来在输入框下方弹出。
      position='bottomLeft'
      disabledDate={(date) => dayjs(date).isAfter(dayjs(), 'day')}
      onConfirm={handleConfirm}
      // needConfirm 模式下 Semi 不会因点击外部而关闭面板，这里手动关闭并丢弃未确定的修改。
      onClickOutSide={() => pickerRef.current?.close()}
      topSlot={
        // w-0 + min-w-full：预设按钮按日历宽度换行，不把面板撑宽。
        <div className='flex flex-wrap gap-1 w-0 min-w-full px-3 pt-3'>
          {USAGE_LOG_DATE_RANGE_PRESETS.map((preset) => {
            const active = preset.key === activePreset?.key;
            return (
              <Button
                key={preset.key}
                size='small'
                htmlType='button'
                aria-pressed={active}
                theme={active ? 'outline' : 'borderless'}
                type={active ? 'primary' : 'tertiary'}
                onClick={() => applyPreset(preset.key)}
              >
                {t(preset.text)}
              </Button>
            );
          })}
        </div>
      }
      triggerRender={() => (
        <Input
          readonly
          showClear
          size='small'
          // 展开 prefix 容器，让起止时间、分隔符和图标使用同一行网格。
          className='[&>.semi-input-prefix]:contents'
          style={{
            display: 'grid',
            gridTemplateColumns: 'minmax(0, 1fr) auto minmax(0, 1fr) auto auto',
            alignItems: 'center',
          }}
          inputStyle={{ minWidth: 0, paddingInlineStart: 12 }}
          prefix={
            <>
              <span
                className='truncate px-3'
                style={{
                  color: startTime
                    ? 'var(--semi-color-text-0)'
                    : 'var(--semi-color-text-2)',
                }}
                title={startTime || undefined}
              >
                {startTime || t('开始时间')}
              </span>
              <span aria-hidden='true'>~</span>
            </>
          }
          value={endTime}
          title={endTime || undefined}
          placeholder={t('结束时间')}
          aria-label={`${t('开始时间')} ${startTime} ~ ${t('结束时间')}`}
          suffix={<IconCalendarClock />}
          onClear={() => {
            formApi.setValue('dateRangePreset', null);
            formApi.setValue('dateRange', []);
            pickerRef.current?.close();
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              pickerRef.current?.open();
            }
          }}
        />
      )}
    />
  );
};

export default UsageLogsDateRangePicker;
