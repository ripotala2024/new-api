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

import React from 'react';

// 三张详细统计卡：访问次数 / 耗时 / 首字。数据来自 /api/log/stat 扩展字段。
const LogStatCards = ({ stat, t, fmtSec, fmtFrt }) => {
  const total = Number(stat.total) || 0;
  const success = Number(stat.success_count) || 0;
  const failed = Number(stat.failed_count) || 0;
  const unknown = Number(stat.unknown_count) || 0;
  const pct = (n) => (total > 0 ? (n / total) * 100 : 0);
  const pctStr = (n) => `${pct(n).toFixed(1)}%`;
  const errorCodes = Array.isArray(stat.error_codes) ? stat.error_codes : [];
  // 百分位为 0 视为无数据/非 PG 降级，显示占位符。
  const pv = (v, fmt) => (Number(v) > 0 ? fmt(v) : '--');

  const cardStyle = {
    background: 'var(--semi-color-bg-1)',
    border: '1px solid var(--semi-color-border)',
    borderRadius: 12,
    padding: '13px 15px',
    boxShadow: '0 2px 8px rgba(0,0,0,0.06)',
  };
  const headStyle = {
    display: 'flex', alignItems: 'center', gap: 7,
    fontSize: 12, color: 'var(--semi-color-text-2)', marginBottom: 6,
  };
  const bigStyle = { fontSize: 22, fontWeight: 700, letterSpacing: '-0.3px' };
  const dot = (c) => ({ width: 7, height: 7, borderRadius: '50%', background: c });
  const sq = (c) => ({ width: 9, height: 9, borderRadius: 3, background: c, marginRight: 8 });

  return (
    <div
      className='w-full'
      style={{
        display: 'grid',
        gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))',
        gap: 14,
        marginTop: 12,
      }}
    >
      {/* 卡片1：访问次数 */}
      <div style={cardStyle}>
        <div style={headStyle}>
          <span style={dot('var(--semi-color-primary)')} />
          {t('访问次数')}
        </div>
        <div style={bigStyle}>{total.toLocaleString()}</div>
        {/* 占比条 */}
        <div style={{ display: 'flex', height: 7, borderRadius: 5, overflow: 'hidden', margin: '10px 0 9px' }}>
          <i style={{ background: 'var(--semi-color-success)', width: `${pct(success)}%` }} />
          <i style={{ background: 'var(--semi-color-danger)', width: `${pct(failed)}%` }} />
          <i style={{ background: 'var(--semi-color-tertiary)', width: `${pct(unknown)}%` }} />
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 5, fontSize: 12.5 }}>
          {[
            [t('成功'), success, 'var(--semi-color-success)'],
            [t('失败'), failed, 'var(--semi-color-danger)'],
            [t('未知'), unknown, 'var(--semi-color-tertiary)'],
          ].map(([name, val, c]) => (
            <div key={name} style={{ display: 'flex', alignItems: 'center' }}>
              <span style={sq(c)} />
              <span style={{ color: 'var(--semi-color-text-2)' }}>{name}</span>
              <span style={{ marginLeft: 'auto', fontWeight: 600 }}>{val.toLocaleString()}</span>
              <span style={{ color: 'var(--semi-color-text-2)', width: 52, textAlign: 'right' }}>
                {pctStr(val)}
              </span>
            </div>
          ))}
        </div>
        {errorCodes.length > 0 && (
          <div style={{ marginTop: 10, paddingTop: 9, borderTop: '1px dashed var(--semi-color-border)' }}>
            <div style={{ fontSize: 11, color: 'var(--semi-color-text-2)', marginBottom: 6 }}>
              {t('错误码分布')}
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
              {errorCodes.map((ec) => (
                <span
                  key={ec.code}
                  style={{
                    fontSize: 12, fontWeight: 600, padding: '3px 8px', borderRadius: 6,
                    background: 'var(--semi-color-danger-light-default)',
                    color: 'var(--semi-color-danger)',
                  }}
                >
                  {ec.code} × {ec.count}
                </span>
              ))}
            </div>
          </div>
        )}
      </div>
      {/* 卡片2：耗时（秒） */}
      <div style={cardStyle}>
        <div style={headStyle}>
          <span style={dot('#0ea5e9')} />
          {t('耗时')}
        </div>
        <div style={bigStyle}>
          {fmtSec(stat.use_time_avg)}<small style={{ fontSize: 12, fontWeight: 500, color: 'var(--semi-color-text-2)', marginLeft: 3 }}>{t('平均')}</small>
        </div>
        <div style={{ display: 'flex', gap: 16, fontSize: 13, color: 'var(--semi-color-text-2)', marginTop: 6 }}>
          <span>{t('最小')} <b style={{ color: 'var(--semi-color-text-0)' }}>{fmtSec(stat.use_time_min)}</b></span>
          <span>{t('最大')} <b style={{ color: 'var(--semi-color-text-0)' }}>{fmtSec(stat.use_time_max)}</b></span>
        </div>
        <div style={{ display: 'flex', gap: 6, marginTop: 10, paddingTop: 9, borderTop: '1px dashed var(--semi-color-border)' }}>
          {[['P50', stat.use_time_p50], ['P95', stat.use_time_p95], ['P99', stat.use_time_p99]].map(([k, v]) => (
            <div key={k} style={{ flex: 1, textAlign: 'center', background: 'var(--semi-color-fill-0)', borderRadius: 7, padding: '5px 3px' }}>
              <div style={{ fontSize: 10, color: 'var(--semi-color-text-2)', letterSpacing: '0.5px' }}>{k}</div>
              <div style={{ fontSize: 14, fontWeight: 700, marginTop: 1 }}>{pv(v, fmtSec)}</div>
            </div>
          ))}
        </div>
      </div>

      {/* 卡片3：首字（毫秒→秒） */}
      <div style={cardStyle}>
        <div style={headStyle}>
          <span style={dot('#8b5cf6')} />
          {t('首字')}
        </div>
        <div style={bigStyle}>
          {fmtFrt(stat.frt_avg)}<small style={{ fontSize: 12, fontWeight: 500, color: 'var(--semi-color-text-2)', marginLeft: 3 }}>{t('平均')}</small>
        </div>
        <div style={{ display: 'flex', gap: 16, fontSize: 13, color: 'var(--semi-color-text-2)', marginTop: 6 }}>
          <span>{t('最小')} <b style={{ color: 'var(--semi-color-text-0)' }}>{fmtFrt(stat.frt_min)}</b></span>
          <span>{t('最大')} <b style={{ color: 'var(--semi-color-text-0)' }}>{fmtFrt(stat.frt_max)}</b></span>
        </div>
        <div style={{ display: 'flex', gap: 6, marginTop: 10, paddingTop: 9, borderTop: '1px dashed var(--semi-color-border)' }}>
          {[['P50', stat.frt_p50], ['P95', stat.frt_p95], ['P99', stat.frt_p99]].map(([k, v]) => (
            <div key={k} style={{ flex: 1, textAlign: 'center', background: 'var(--semi-color-fill-0)', borderRadius: 7, padding: '5px 3px' }}>
              <div style={{ fontSize: 10, color: 'var(--semi-color-text-2)', letterSpacing: '0.5px' }}>{k}</div>
              <div style={{ fontSize: 14, fontWeight: 700, marginTop: 1 }}>{pv(v, fmtFrt)}</div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
};

export default LogStatCards;
