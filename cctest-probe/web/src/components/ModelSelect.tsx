import { Space, Select, Typography } from 'antd';

import type { CatalogTier, ProbeProto } from '../lib/types';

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
 * # 两种 scope 的标注语义完全不同
 *
 * quality：cctest 只认 claude / codex，provider 归类不出的模型（如
 * text-embedding-3-small、mog-1）选中保存会被后端拒掉，故标灰提示。藏起来
 * 会让人以为候选拉漏了，不标则让人白跑一趟保存。
 *
 * availability：探针对**任何**模型都有协议可走，归类不出走 OpenAI 兼容端点
 * 照样探通（契约 §2.3）。这里标的是"走哪路协议"，纯信息，不含可用性判断。
 * 此前这一段借用 quality 的 provider 字段，把 gemini / deepseek / glm 等 75 个
 * 实际探得通的模型标成"无法归类 provider"——质量侧的约束搬错了地方。
 */

/** 三路协议的展示名。键与后端 availability.ProtoKind.String() 对应。 */
const protoLabels: Record<ProbeProto, string> = {
  anthropic: 'anthropic 原生',
  responses: 'responses 原生',
  chat_completions: 'OpenAI 兼容',
};

export function ModelSelect({
  value,
  onChange,
  catalog,
  placeholder,
  scope,
}: {
  value: string[];
  onChange: (next: string[]) => void;
  /** undefined 表示候选还在加载或拉取整体失败，此时退化为纯手输框 */
  catalog?: CatalogTier;
  placeholder: string;
  /** 决定每项右侧标注什么：质量看 provider 可用性，可用性看探针协议 */
  scope: 'quality' | 'availability';
}) {
  const models = catalog?.models ?? [];
  const options = models.map((m) => {
    // 可用性：标协议。恒有值，故不存在"标灰的不可用项"这一态。
    if (scope === 'availability') {
      return {
        value: m.id,
        label: (
          <Space size={6}>
            <Text>{m.id}</Text>
            <Text type="secondary" style={{ fontSize: 11 }}>
              {protoLabels[m.proto] ?? m.proto}
            </Text>
          </Space>
        ),
      };
    }
    // 质量：provider 归类不出的标灰，选中保存会被拒。
    return {
      value: m.id,
      label: m.provider ? (
        m.id
      ) : (
        <Space size={6}>
          <Text type="secondary">{m.id}</Text>
          <Text type="secondary" style={{ fontSize: 11 }}>
            cctest 不支持，保存会被拒
          </Text>
        </Space>
      ),
    };
  });

  // 已选中但 cctest 归类不出的那几个。
  //
  // 只认候选里**明确**归类不出的项：手输的名字不在候选里（候选不是白名单，
  // 见上方注释），对它做前缀判断等于在前端复制一份后端规则，两边迟早不一致。
  // 带 @provider 显式写法的也不该报——那正是绕过归类的正解。
  const rejected =
    scope === 'quality'
      ? value.filter((id) => models.some((m) => m.id === id && !m.provider))
      : [];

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
        // 选中的 tag 只显示模型名：标注属于"选之前要知道的信息"，而一个
        // 分组可选到 19 个模型，每个 tag 都挂一句注解会把框挤爆——那正是
        // 此前"无法归类 provider"刷满整片区域的形状。
        optionLabelProp="value"
        // 候选清单可达 26 项，默认的子串匹配够用；关掉它会让输入变成纯过滤
        filterOption={(input, option) =>
          String(option?.value ?? '')
            .toLowerCase()
            .includes(input.toLowerCase())
        }
      />
      {/* tag 上不再挂注解（optionLabelProp="value"），故质量段"这几个会被
          拒"要在框下补一行，否则保存失败时没有任何线索。
          只列已选中的那几个，不复述整份候选。 */}
      {scope === 'quality' && rejected.length > 0 && (
        <Text type="warning" style={{ fontSize: 12 }}>
          {rejected.join('、')} 不是 cctest 支持的 claude / codex 类，保存会被拒；
          若是别名可写成 名字@claude 或 名字@codex
        </Text>
      )}
      {catalog?.error && (
        <Text type="secondary" style={{ fontSize: 12 }}>
          候选拉取失败（{catalog.error}），可直接手输模型名
        </Text>
      )}
    </Space>
  );
}
