import { useState } from 'react';
import { notify } from '@/lib/notify';
import { modeltestApi } from '../api';
import type { StepResult } from '../types';

// ---------- Types ----------

type Props = {
  sessionId: number;
  baseUrl: string;
  apiKeyMasked: string;
  model: string;
  initialResult?: StepResult;
  initialNote?: string;
  onResultUpdate?: () => void;
};

// ---------- Sub-component: param row with copy button ----------

type ParamRowProps = {
  label: string;
  value: string;
  onCopy: () => void;
  copyLabel?: string;
};

function ParamRow({ label, value, onCopy, copyLabel = '复制' }: ParamRowProps) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-20 flex-shrink-0 text-gray-500 text-sm">{label}：</span>
      <code className="flex-1 truncate rounded bg-gray-100 px-2 py-1 text-sm">{value}</code>
      <button
        type="button"
        aria-label={`复制 ${label}`}
        className="rounded border border-gray-300 px-2 py-1 text-xs hover:bg-gray-50 active:bg-gray-100"
        onClick={onCopy}
      >
        {copyLabel}
      </button>
    </div>
  );
}

// ---------- Main component ----------

export function StepCcTestTab({
  sessionId,
  baseUrl,
  apiKeyMasked,
  model,
  initialResult,
  initialNote,
  onResultUpdate,
}: Props) {
  const [iframeFailed, setIframeFailed] = useState(false);
  const [stepResult, setStepResult] = useState<'pass' | 'fail' | 'skip'>(
    initialResult && initialResult !== 'pending' ? initialResult : 'pass',
  );
  const [note, setNote] = useState(initialNote ?? '');
  const [stepResultSaving, setStepResultSaving] = useState(false);
  const [copyingKey, setCopyingKey] = useState(false);

  const copyText = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      notify.success(`${label} 已复制`);
    } catch (e: unknown) {
      notify.error('复制失败，请手动复制');
    }
  };

  const copyApiKey = async () => {
    if (copyingKey) return;
    setCopyingKey(true);
    try {
      const resp = await modeltestApi.revealKey(sessionId);
      const apiKey = resp.data.api_key;
      await navigator.clipboard.writeText(apiKey);
      notify.success('API Key 已复制（5 分钟内有效）');
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : '获取 API Key 失败';
      notify.error(msg);
    } finally {
      setCopyingKey(false);
    }
  };

  const saveStepResult = async () => {
    const trimmedNote = note.trim();
    if ([...trimmedNote].length < 10) {
      notify.error('备注至少需要 10 个字符');
      return;
    }
    setStepResultSaving(true);
    try {
      await modeltestApi.updateStepResult(sessionId, {
        step_no: 3,
        result: stepResult,
        note: trimmedNote,
      });
      notify.success('Step 3 已保存');
      onResultUpdate?.();
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : '保存失败';
      notify.error(msg);
    } finally {
      setStepResultSaving(false);
    }
  };

  return (
    <div className="space-y-4">
      <div className="rounded border border-gray-200 bg-white p-4">
        <p className="mb-3 text-sm font-medium text-gray-700">
          在下方 cctest.ai 中进行深度测试，使用以下参数连接：
        </p>
        <div className="space-y-2">
          <ParamRow
            label="Base URL"
            value={baseUrl}
            onCopy={() => copyText(baseUrl, 'Base URL')}
          />
          <ParamRow
            label="API Key"
            value={apiKeyMasked}
            onCopy={copyApiKey}
            copyLabel={copyingKey ? '获取中…' : '复制明文'}
          />
          <ParamRow
            label="Model"
            value={model}
            onCopy={() => copyText(model, 'Model')}
          />
        </div>
      </div>

      {!iframeFailed ? (
        <iframe
          src="https://cctest.ai/zh"
          title="cctest.ai"
          className="h-[600px] w-full rounded border border-gray-200"
          sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
          onError={() => setIframeFailed(true)}
        />
      ) : (
        <div className="rounded border border-yellow-200 bg-yellow-50 p-4 text-sm text-yellow-800">
          <p className="mb-2">iframe 加载失败，请直接在新窗口打开：</p>
          <a
            href="https://cctest.ai/zh"
            target="_blank"
            rel="noreferrer"
            className="inline-block rounded bg-blue-600 px-4 py-2 text-sm text-white hover:bg-blue-700"
          >
            打开 cctest.ai
          </a>
        </div>
      )}

      <div className="rounded border border-gray-200 bg-white p-4 space-y-3">
        <p className="text-sm font-medium text-gray-700">Step 3 结论</p>

        <textarea
          className="w-full rounded border border-gray-300 px-3 py-2 text-sm focus:outline-none focus:ring-1 focus:ring-blue-500"
          rows={3}
          placeholder="深度测试备注（必填，至少 10 字）…"
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />

        <div className="flex flex-wrap items-center gap-3">
          <span className="text-sm font-medium text-gray-700">本步结论：</span>
          {(['pass', 'fail', 'skip'] as const).map((v) => (
            <label key={v} className="flex items-center gap-1 text-sm cursor-pointer">
              <input
                type="radio"
                name="step3-result"
                value={v}
                checked={stepResult === v}
                onChange={() => setStepResult(v)}
                className="accent-blue-600"
              />
              <span
                className={
                  v === 'pass'
                    ? 'text-green-700'
                    : v === 'fail'
                      ? 'text-red-600'
                      : 'text-gray-500'
                }
              >
                {v === 'pass' ? '通过' : v === 'fail' ? '失败' : '跳过'}
              </span>
            </label>
          ))}
          <button
            type="button"
            aria-label="保存第3步结果"
            disabled={stepResultSaving}
            onClick={saveStepResult}
            className="ml-auto rounded bg-blue-600 px-4 py-1.5 text-sm text-white hover:bg-blue-700 disabled:opacity-50"
          >
            {stepResultSaving ? '保存中…' : '保存本步'}
          </button>
        </div>
      </div>
    </div>
  );
}
