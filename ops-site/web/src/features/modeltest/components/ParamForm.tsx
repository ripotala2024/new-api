import { useState } from 'react';
import type { CreateSessionPayload, ProviderType } from '../types';

type Props = {
  onSubmit: (payload: CreateSessionPayload) => void;
  loading: boolean;
};

const PROVIDERS: ProviderType[] = ['openai', 'openai-compatible', 'claude', 'gemini'];

export function ParamForm({ onSubmit, loading }: Props) {
  const [providerType, setProviderType] = useState<ProviderType>('openai-compatible');
  const [baseUrl, setBaseUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [model, setModel] = useState('');
  const [label, setLabel] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [error, setError] = useState('');

  const canSubmit = baseUrl.trim() && apiKey.trim() && model.trim() && !loading;

  const submit = () => {
    if (!/^https?:\/\//.test(baseUrl)) {
      setError('Base URL 必须以 http:// 或 https:// 开头');
      return;
    }
    setError('');
    onSubmit({
      provider_type: providerType,
      base_url: baseUrl.trim(),
      api_key: apiKey,
      model: model.trim(),
      label: label.trim() ? label.trim() : '',
    });
  };

  return (
    <form
      className="space-y-3 rounded-md border p-4"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      <div>
        <label className="block text-sm font-medium">Provider Type</label>
        <select
          className="mt-1 w-full rounded border px-2 py-1"
          value={providerType}
          onChange={(e) => setProviderType(e.target.value as ProviderType)}
        >
          {PROVIDERS.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      </div>
      <div>
        <label className="block text-sm font-medium">Base URL</label>
        <input
          aria-label="Base URL"
          className="mt-1 w-full rounded border px-2 py-1"
          placeholder="https://api.example.com/v1"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
        />
      </div>
      <div>
        <label className="block text-sm font-medium">API Key</label>
        <div className="flex gap-2">
          <input
            aria-label="API Key"
            type={showKey ? 'text' : 'password'}
            className="mt-1 flex-1 rounded border px-2 py-1"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
          />
          <button
            type="button"
            className="mt-1 rounded border px-2 text-sm"
            onClick={() => setShowKey((v) => !v)}
          >
            {showKey ? '隐藏' : '显示'}
          </button>
        </div>
      </div>
      <div>
        <label className="block text-sm font-medium">Model</label>
        <input
          aria-label="Model"
          className="mt-1 w-full rounded border px-2 py-1"
          value={model}
          onChange={(e) => setModel(e.target.value)}
        />
      </div>
      <div>
        <label className="block text-sm font-medium">备注（可选）</label>
        <input
          aria-label="备注"
          className="mt-1 w-full rounded border px-2 py-1"
          maxLength={200}
          value={label}
          onChange={(e) => setLabel(e.target.value)}
        />
      </div>
      {error && <p className="text-sm text-red-600">{error}</p>}
      <button
        type="submit"
        disabled={!canSubmit}
        className="rounded bg-blue-600 px-4 py-2 text-white disabled:opacity-50"
      >
        {loading ? '创建中…' : '创建测试会话'}
      </button>
    </form>
  );
}
