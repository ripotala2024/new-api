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

import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Col,
  Form,
  Row,
  Space,
  Spin,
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

const DYNAMIC_PRICING_PLACEHOLDER = JSON.stringify(
  {
    'gemini-2.5-pro': {
      model: 'gemini-2.5-pro',
      tiers: [
        { max_input_tokens: 256000, input_ratio: 1, output_ratio: 1 },
        { max_input_tokens: 1000000, input_ratio: 4, output_ratio: 4 },
      ],
    },
  },
  null,
  2,
);

/**
 * 校验 DynamicPricing JSON：
 *   - 顶层必须是对象；
 *   - 每个值含非空 tiers 数组；
 *   - tiers 按 max_input_tokens 单调递增，0/-1 只能出现在最后一档；
 *   - input_ratio / output_ratio > 0。
 * 返回 "" 表示合法，否则返回错误信息。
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
    return '顶层必须为对象：{ model: { tiers: [...] } }';
  }
  for (const [model, rule] of Object.entries(obj)) {
    if (!rule || typeof rule !== 'object') {
      return `模型 ${model} 的规则必须是对象`;
    }
    const tiers = rule.tiers;
    if (!Array.isArray(tiers) || tiers.length === 0) {
      return `模型 ${model} 的 tiers 必须是非空数组`;
    }
    let prevFinite = -Infinity;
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
      const max = t.max_input_tokens;
      if (typeof max !== 'number') {
        return `模型 ${model} 第 ${i} 档 max_input_tokens 必须是数字`;
      }
      if (max <= 0) {
        // +∞ 档只能是最后一档
        if (i !== tiers.length - 1) {
          return `模型 ${model}：+∞ 档（0/-1）只能出现在最后一档`;
        }
      } else {
        if (max <= prevFinite) {
          return `模型 ${model}：tiers 必须按 max_input_tokens 单调递增`;
        }
        prevFinite = max;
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
          <Col xs={24} sm={16}>
            <Form.TextArea
              label={t('动态定价规则')}
              extraText={t(
                '键为模型名（支持通配如 gpt-4-gizmo-*），值含 tiers 数组；档位按 max_input_tokens 升序，0/-1 代表 +∞ 档且只能位于最后。',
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
        </Row>
      </Form>
      <Space>
        <Button onClick={onSubmit}>{t('保存动态定价规则')}</Button>
        <Button onClick={onFormat}>{t('格式化')}</Button>
      </Space>
    </Spin>
  );
}
