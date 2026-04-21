/*
Copyright (C) 2026 QuantumNous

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

import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Col,
  Empty,
  Form,
  Row,
  Space,
  Spin,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import {
  compareObjects,
  API,
  showError,
  showSuccess,
  showWarning,
  verifyJSON,
} from '../../../helpers';
import { useTranslation } from 'react-i18next';

// 3 档示例：标准价 / 长上下文加价 / 超长上下文兜底。双字段闭区间表达。
const DYNAMIC_PRICING_PLACEHOLDER = JSON.stringify(
  {
    'gemini-2.5-pro': {
      model: 'gemini-2.5-pro',
      tiers: [
        { min_input_tokens: 0, max_input_tokens: 32000, input_ratio: 1, output_ratio: 1 },
        { min_input_tokens: 32001, max_input_tokens: 200000, input_ratio: 2, output_ratio: 2 },
        { min_input_tokens: 200001, max_input_tokens: -1, input_ratio: 4, output_ratio: 4 },
      ],
    },
  },
  null,
  2,
);

// 格式化 token 数：-1 显示 +∞；大数转 K / M 便于阅读。0 现在是合法下界。
function formatTokenCount(n) {
  if (n === -1) return '+∞';
  if (typeof n !== 'number') return String(n);
  if (Math.abs(n) >= 1_000_000 && n % 100_000 === 0) {
    return `${n / 1_000_000}M`;
  }
  if (Math.abs(n) >= 1_000 && n % 100 === 0) {
    return `${n / 1_000}K`;
  }
  return String(n);
}

/**
 * 把 JSON 字符串解析为可渲染的规则预览数组：
 *   [{ model, tiers: [{ lower, upper, inputRatio, outputRatio, isInfinite }] }]
 * 直接读取双字段，不再推导 lower。
 */
function buildPreview(text) {
  if (!text || !text.trim()) return { rules: [] };
  let obj;
  try {
    obj = JSON.parse(text);
  } catch (e) {
    return { error: 'parse' };
  }
  if (typeof obj !== 'object' || Array.isArray(obj) || obj === null) {
    return { error: 'shape' };
  }
  const rules = [];
  for (const [model, rule] of Object.entries(obj)) {
    if (!rule || typeof rule !== 'object' || !Array.isArray(rule.tiers)) {
      continue;
    }
    // 与后端 normalize 一致：按 min 升序，+∞ 档排到最后
    const sorted = [...rule.tiers].sort((a, b) => {
      if (a?.max_input_tokens === -1) return 1;
      if (b?.max_input_tokens === -1) return -1;
      const ai = typeof a?.min_input_tokens === 'number' ? a.min_input_tokens : 0;
      const bi = typeof b?.min_input_tokens === 'number' ? b.min_input_tokens : 0;
      return ai - bi;
    });
    const tiers = sorted.map((t) => {
      const min = typeof t?.min_input_tokens === 'number' ? t.min_input_tokens : 0;
      const max = typeof t?.max_input_tokens === 'number' ? t.max_input_tokens : -1;
      const isInfinite = max === -1;
      return {
        lower: min,
        upper: isInfinite ? -1 : max,
        inputRatio: t?.input_ratio,
        outputRatio: t?.output_ratio,
        isInfinite,
      };
    });
    rules.push({ model, tiers });
  }
  return { rules };
}

/**
 * 校验 DynamicPricing JSON：
 *   - 顶层对象；每模型含非空 tiers 数组；
 *   - input_ratio / output_ratio > 0；
 *   - min_input_tokens >= 0，min <= max（max=-1 除外）；
 *   - 第 0 档 min=0；相邻档 tiers[i+1].min == tiers[i].max + 1；
 *   - -1 只能出现在最后一档的 max_input_tokens。
 */
function validateDynamicPricingJSON(text) {
  if (!text || !text.trim()) return '';
  let obj;
  try {
    obj = JSON.parse(text);
  } catch (e) {
    return '不是合法的 JSON 字符串';
  }
  if (typeof obj !== 'object' || Array.isArray(obj) || obj === null) {
    return '顶层必须为对象：{ 模型名: { tiers: [...] } }';
  }
  for (const [model, rule] of Object.entries(obj)) {
    if (!rule || typeof rule !== 'object') {
      return `模型 ${model} 的规则必须是对象`;
    }
    const tiers = rule.tiers;
    if (!Array.isArray(tiers) || tiers.length === 0) {
      return `模型 ${model} 的 tiers 必须是非空数组`;
    }
    for (let i = 0; i < tiers.length; i++) {
      const t = tiers[i];
      if (!t || typeof t !== 'object') {
        return `模型 ${model} 第 ${i} 档格式非法`;
      }
      if (typeof t.input_ratio !== 'number' || t.input_ratio <= 0) {
        return `模型 ${model} 第 ${i} 档 input_ratio 必须 > 0`;
      }
      if (typeof t.output_ratio !== 'number' || t.output_ratio <= 0) {
        return `模型 ${model} 第 ${i} 档 output_ratio 必须 > 0`;
      }
      if (typeof t.min_input_tokens !== 'number' || t.min_input_tokens < 0) {
        return `模型 ${model} 第 ${i} 档 min_input_tokens 必须是 >= 0 的数字`;
      }
      if (typeof t.max_input_tokens !== 'number') {
        return `模型 ${model} 第 ${i} 档 max_input_tokens 必须是数字`;
      }
      if (t.max_input_tokens === -1) {
        if (i !== tiers.length - 1) {
          return `模型 ${model}：-1（+∞）只能出现在最后一档的 max_input_tokens`;
        }
      } else {
        if (t.max_input_tokens < 0) {
          return `模型 ${model} 第 ${i} 档 max_input_tokens 非法（仅 -1 表示 +∞）`;
        }
        if (t.min_input_tokens > t.max_input_tokens) {
          return `模型 ${model} 第 ${i} 档区间非法：min_input_tokens 不能大于 max_input_tokens`;
        }
      }
    }
    if (tiers[0].min_input_tokens !== 0) {
      return `模型 ${model}：第 0 档 min_input_tokens 必须为 0`;
    }
    for (let i = 1; i < tiers.length; i++) {
      const prevMax = tiers[i - 1].max_input_tokens;
      if (prevMax === -1) {
        return `模型 ${model}：-1（+∞）只能出现在最后一档的 max_input_tokens`;
      }
      const expected = prevMax + 1;
      if (tiers[i].min_input_tokens !== expected) {
        return `模型 ${model}：相邻档区间不连续，第 ${i} 档应从 ${expected} 开始`;
      }
    }
  }
  return '';
}

export default function DynamicPricingSettings(props) {
  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState({ DynamicPricing: '' });
  const [inputsRow, setInputsRow] = useState({ DynamicPricing: '' });
  const refForm = useRef();
  const { t } = useTranslation();

  const preview = useMemo(() => buildPreview(inputs.DynamicPricing), [
    inputs.DynamicPricing,
  ]);

  async function onSubmit() {
    const err = validateDynamicPricingJSON(inputs.DynamicPricing);
    if (err) {
      showError(t(err));
      return;
    }
    try {
      await refForm.current
        .validate()
        .then(() => {
          const updateArray = compareObjects(inputs, inputsRow);
          if (!updateArray.length)
            return showWarning(t('你似乎并没有修改什么'));

          const requestQueue = updateArray.map((item) =>
            API.put('/api/option/', { key: item.key, value: inputs[item.key] }),
          );

          setLoading(true);
          Promise.all(requestQueue)
            .then((res) => {
              if (res.includes(undefined)) {
                return showError(
                  requestQueue.length > 1
                    ? t('部分保存失败，请重试')
                    : t('保存失败'),
                );
              }
              for (let i = 0; i < res.length; i++) {
                if (!res[i].data.success) {
                  return showError(res[i].data.message);
                }
              }
              showSuccess(t('保存成功'));
              props.refresh();
            })
            .catch((error) => {
              console.error('Unexpected error:', error);
              showError(t('保存失败，请重试'));
            })
            .finally(() => setLoading(false));
        })
        .catch(() => showError(t('请检查输入')));
    } catch (error) {
      showError(t('请检查输入'));
      console.error(error);
    }
  }

  function onFormat() {
    try {
      if (!inputs.DynamicPricing || !inputs.DynamicPricing.trim()) return;
      const pretty = JSON.stringify(JSON.parse(inputs.DynamicPricing), null, 2);
      setInputs({ ...inputs, DynamicPricing: pretty });
      refForm.current?.setValues({ ...inputs, DynamicPricing: pretty });
    } catch (e) {
      showError(t('JSON 格式化失败：输入不是合法 JSON'));
    }
  }

  useEffect(() => {
    const v = props.options?.DynamicPricing ?? '';
    const next = { DynamicPricing: v };
    setInputs(next);
    setInputsRow(structuredClone(next));
    refForm.current?.setValues(next);
  }, [props.options]);

  return (
    <Spin spinning={loading}>
      <Banner
        type='info'
        description={t(
          '动态定价规则：当请求的 prompt token 数落入指定档位时，以档位倍率覆盖模型基础倍率。若模型已配置「按次固定价」，则静态价优先，动态规则不生效。',
        )}
        style={{ marginBottom: 12 }}
        fullMode={false}
      />
      <Form
        values={inputs}
        getFormApi={(formAPI) => (refForm.current = formAPI)}
        style={{ marginBottom: 15 }}
      >
        <Row gutter={16}>
          <Col xs={24} sm={14}>
            <Form.TextArea
              label={t('动态定价规则')}
              extraText={t(
                '键为模型名（支持通配如 gpt-4-gizmo-*），值含 tiers 数组；每档为 [min_input_tokens, max_input_tokens] 闭区间；第 0 档 min 必须为 0，相邻档必须严格衔接（next.min = prev.max + 1），-1 代表 +∞ 且仅可出现在最后一档的 max_input_tokens。',
              )}
              placeholder={DYNAMIC_PRICING_PLACEHOLDER}
              field={'DynamicPricing'}
              autosize={{ minRows: 10, maxRows: 24 }}
              trigger='blur'
              stopValidateWithError
              rules={[
                {
                  validator: (rule, value) => verifyJSON(value),
                  message: '不是合法的 JSON 字符串',
                },
              ]}
              onChange={(value) =>
                setInputs({ ...inputs, DynamicPricing: value })
              }
            />
          </Col>
          <Col xs={24} sm={10}>
            <DynamicPricingPreview preview={preview} t={t} />
          </Col>
        </Row>
      </Form>
      <Space>
        <Button onClick={onSubmit}>{t('保存动态定价规则')}</Button>
        <Button onClick={onFormat}>{t('格式化')}</Button>
      </Space>
    </Spin>
  );
}

/**
 * 实时语义预览面板。统一渲染为「lower ~ upper」闭区间。
 */
function DynamicPricingPreview({ preview, t }) {
  const { Text } = Typography;

  if (preview?.error === 'parse') {
    return (
      <Banner
        type='warning'
        fullMode={false}
        description={t('当前 JSON 暂不合法，修正后将在此自动展示档位预览。')}
      />
    );
  }
  if (preview?.error === 'shape') {
    return (
      <Banner
        type='warning'
        fullMode={false}
        description={t('顶层必须为对象：{ 模型名: { tiers: [...] } }')}
      />
    );
  }

  const rules = preview?.rules ?? [];
  if (rules.length === 0) {
    return (
      <div style={{ padding: '24px 8px' }}>
        <Empty
          description={
            <Text type='tertiary'>
              {t('填入规则后将在此处展示每档的 token 区间与倍率。')}
            </Text>
          }
        />
      </div>
    );
  }

  return (
    <div
      style={{
        border: '1px solid var(--semi-color-border)',
        borderRadius: 6,
        padding: 12,
        maxHeight: 520,
        overflow: 'auto',
      }}
    >
      <Text strong>{t('规则预览')}</Text>
      <div style={{ marginTop: 8 }}>
        {rules.map((r) => (
          <div key={r.model} style={{ marginBottom: 12 }}>
            <Tag color='blue' style={{ marginBottom: 6 }}>
              {r.model}
            </Tag>
            {r.tiers.map((tier, idx) => {
              const lowerLabel = formatTokenCount(tier.lower);
              const upperLabel = tier.isInfinite
                ? '+∞'
                : formatTokenCount(tier.upper);
              const rangeLabel = `${lowerLabel} ~ ${upperLabel} tokens`;
              return (
                <div
                  key={idx}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 8,
                    padding: '4px 0',
                    fontSize: 13,
                    lineHeight: 1.6,
                  }}
                >
                  <Tag size='small' color='grey'>
                    {t('档')}#{idx}
                  </Tag>
                  <Text>{rangeLabel}</Text>
                  <Text type='tertiary'>→</Text>
                  <Text>
                    {t('输入')} {tier.inputRatio}x / {t('输出')}{' '}
                    {tier.outputRatio}x
                  </Text>
                  {tier.isInfinite && (
                    <Tag size='small' color='orange'>
                      {t('兜底档')}
                    </Tag>
                  )}
                </div>
              );
            })}
          </div>
        ))}
      </div>
    </div>
  );
}
