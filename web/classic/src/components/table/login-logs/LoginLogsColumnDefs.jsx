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
import { Avatar, Space, Tag, Typography } from '@douyinfe/semi-ui';
import { stringToColor } from '../../../helpers/render';

const renderTimestamp = (timestampInSeconds) => {
  const date = new Date(timestampInSeconds * 1000);
  const year = date.getFullYear();
  const month = ('0' + (date.getMonth() + 1)).slice(-2);
  const day = ('0' + date.getDate()).slice(-2);
  const hours = ('0' + date.getHours()).slice(-2);
  const minutes = ('0' + date.getMinutes()).slice(-2);
  const seconds = ('0' + date.getSeconds()).slice(-2);
  return `${year}-${month}-${day} ${hours}:${minutes}:${seconds}`;
};

// 登录方式本地化映射，与后端 loginMethodFromContext 取值保持一致。
const LOGIN_METHOD_META = {
  password: { color: 'blue', label: '密码登录' },
  '2fa': { color: 'violet', label: '二步验证' },
  passkey: { color: 'cyan', label: '通行密钥' },
  wechat: { color: 'green', label: '微信' },
  telegram: { color: 'light-blue', label: 'Telegram' },
  unknown: { color: 'grey', label: '未知' },
};

const renderLoginMethod = (method, t) => {
  if (!method) {
    return (
      <Tag color='grey' shape='circle'>
        {t('未知')}
      </Tag>
    );
  }
  // OAuth 形如 oauth:github，截取 provider 展示。
  if (method.startsWith('oauth:')) {
    const provider = method.slice('oauth:'.length);
    return (
      <Tag color='orange' shape='circle'>
        {`OAuth: ${provider}`}
      </Tag>
    );
  }
  const meta = LOGIN_METHOD_META[method] || { color: 'grey', label: method };
  return (
    <Tag color={meta.color} shape='circle'>
      {LOGIN_METHOD_META[method] ? t(meta.label) : meta.label}
    </Tag>
  );
};

// 解析 other 字段中的 user_agent 等结构化信息。
const parseOther = (other) => {
  if (!other) return null;
  try {
    return JSON.parse(other);
  } catch (e) {
    return null;
  }
};

// 从 User-Agent 粗解析出"操作系统 / 浏览器"，用于列表精简展示；
// 完整原始 UA 仍可在详情弹窗查看。
const summarizeUserAgent = (ua) => {
  if (!ua) return '';
  const os =
    /Windows NT 10/.test(ua) ? 'Windows' :
    /Windows/.test(ua) ? 'Windows' :
    /Mac OS X|Macintosh/.test(ua) ? 'macOS' :
    /Android/.test(ua) ? 'Android' :
    /iPhone|iPad|iOS/.test(ua) ? 'iOS' :
    /Linux/.test(ua) ? 'Linux' : '';
  const browser =
    /Edg\//.test(ua) ? 'Edge' :
    /OPR\/|Opera/.test(ua) ? 'Opera' :
    /Chrome\//.test(ua) ? 'Chrome' :
    /Firefox\//.test(ua) ? 'Firefox' :
    /Safari\//.test(ua) ? 'Safari' : '';
  return [os, browser].filter(Boolean).join(' · ');
};

export const getLoginLogsColumns = ({
  t,
  COLUMN_KEYS,
  copyText,
  openContentModal,
  isAdminUser,
}) => {
  return [
    {
      key: COLUMN_KEYS.CREATED_TIME,
      title: t('登录时间'),
      dataIndex: 'created_at',
      render: (text) => <div>{text ? renderTimestamp(text) : '-'}</div>,
    },
    {
      key: COLUMN_KEYS.USERNAME,
      title: t('用户'),
      dataIndex: 'username',
      render: (text, record) => {
        if (!isAdminUser) {
          return <></>;
        }
        const displayText = String(record.username || '?');
        return (
          <Space>
            <Avatar size='extra-small' color={stringToColor(displayText)}>
              {displayText.slice(0, 1)}
            </Avatar>
            <Typography.Text>{displayText}</Typography.Text>
          </Space>
        );
      },
    },
    {
      key: COLUMN_KEYS.LOGIN_METHOD,
      title: t('登录方式'),
      dataIndex: 'login_method',
      render: (text) => <div>{renderLoginMethod(text, t)}</div>,
    },
    {
      key: COLUMN_KEYS.IP,
      title: t('IP 地址'),
      dataIndex: 'ip',
      render: (text) =>
        text ? (
          <Tag
            color='white'
            shape='circle'
            onClick={() => copyText(text)}
          >
            {text}
          </Tag>
        ) : (
          '-'
        ),
    },
    {
      key: COLUMN_KEYS.USER_AGENT,
      title: t('客户端'),
      dataIndex: 'user_agent',
      render: (text, record) => {
        const other = parseOther(record.other);
        const ua = other?.user_agent || '';
        const summary = summarizeUserAgent(ua);
        if (!ua) return '-';
        return (
          <Typography.Text
            ellipsis={{ showTooltip: { content: ua } }}
            style={{ maxWidth: 220 }}
          >
            {summary || ua}
          </Typography.Text>
        );
      },
    },
    {
      key: COLUMN_KEYS.CONTENT,
      title: t('详情'),
      dataIndex: 'content',
      render: (text, record) => {
        const other = parseOther(record.other);
        const userAgent = other?.user_agent || '';
        return (
          <Typography.Text
            ellipsis={{ showTooltip: true }}
            style={{ maxWidth: 360 }}
            onClick={() => {
              const detail = {
                ...record,
                other: other || record.other,
              };
              openContentModal(JSON.stringify(detail, null, 2));
            }}
          >
            <div>{text || userAgent || '-'}</div>
          </Typography.Text>
        );
      },
    },
  ];
};
