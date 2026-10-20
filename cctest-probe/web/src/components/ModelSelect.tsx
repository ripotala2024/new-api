import { Space, Select, Typography } from 'antd';

import type { CatalogTier } from '../lib/types';

const { Text } = Typography;

/**
 * 模型输入框：带候选下拉，同时保留手输。
 *
 * # 为什么是 mode="tags" 而不是 mode="multiple"
 *
 * 候选来自目标站的 /v1/models，而它**不是可调用模型的白名单**。实测
 * （2026-10-20）tier3 的 /v1/models 只回 13 个 claude/grok，里面没有
 * gpt-5.6-sol 与 gpt-6.1-sol——而这两个正是 tier3 当时配着并且探得通的
 * 模型，直接拿该档 sk 打 /v1/chat/completions 两个都返 200。
 *
 * 所以候选只能当输入提示。换成 multiple 会让运维配不出当前已经在正常
 * 工作的配置，也配不出 名字@provider 这种显式指定写法。
 *
 * # provider 为空的候选
 *
 * 目标站清单里混着 text-embedding-3-small、mog-1 这类探针无法构造请求的
 * 模型。它们照常列出但标灰并缀上提示——藏起来会让人以为是候选拉漏了，
 * 不标则会让人选中、保存、被拒，白跑一趟。
 */
export function ModelSelect({
  value,
  onChange,
  catalog,
  placeholder,
}: {
  value: string[];
  onChange: (next: string[]) => void;
  /** undefined 表示候选还在加载或拉取整体失败，此时退化为纯手输框 */
  catalog?: CatalogTier;
  placeholder: string;
}) {
  const models = catalog?.models ?? [];
  const options = models.map((m) => ({
    value: m.id,
    label: m.provider ? (
      m.id
    ) : (
      <Space size={6}>
        <Text type="secondary">{m.id}</Text>
        <Text type="secondary" style={{ fontSize: 11 }}>
          无法归类 provider
        </Text>
      </Space>
    ),
  }));

  return (
    <Space direction="vertical" size={4} style={{ width: '100%' }}>
      <Select
        mode="tags"
        value={value}
        onChange={onChange}
        options={options}
        placeholder={placeholder}
        style={{ width: '100%', maxWidth: 560 }}
        tokenSeparators={[',', ' ']}
        // 候选清单可达 26 项，默认的子串匹配够用；关掉它会让输入变成纯过滤
        filterOption={(input, option) =>
          String(option?.value ?? '')
            .toLowerCase()
            .includes(input.toLowerCase())
        }
      />
      {catalog?.error && (
        <Text type="secondary" style={{ fontSize: 12 }}>
          候选拉取失败（{catalog.error}），可直接手输模型名
        </Text>
      )}
    </Space>
  );
}
