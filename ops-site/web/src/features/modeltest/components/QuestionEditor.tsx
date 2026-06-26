// ops-site/web/src/features/modeltest/components/QuestionEditor.tsx
import { useEffect, useState } from 'react';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import { modeltestApi } from '../api';
import type { Question, QuestionBank } from '../types';

const CATEGORIES = ['math', 'logic', 'code', 'chinese', 'general'] as const;

export function QuestionEditor() {
  const [orig, setOrig] = useState<QuestionBank | null>(null);
  const [qb, setQb] = useState<QuestionBank | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    modeltestApi.getQuestions().then((r) => {
      setOrig(JSON.parse(JSON.stringify(r.data)));
      setQb(r.data);
    }).catch(() => {
      notify.error('题库加载失败');
    });
  }, []);

  const dirty = JSON.stringify(orig) !== JSON.stringify(qb);

  const validate = (): string | null => {
    if (!qb) return '题库未加载';
    const seen1 = new Set<string>();
    for (const q of qb.step1_identity) {
      if (!q.id.trim() || !q.prompt.trim()) return 'step1: id 与 prompt 必填';
      if (seen1.has(q.id)) return `step1: id ${q.id} 重复`;
      seen1.add(q.id);
    }
    const seen2 = new Set<string>();
    for (const q of qb.step2_intelligence) {
      if (!q.id.trim() || !q.prompt.trim()) return 'step2: id 与 prompt 必填';
      if (!q.category || !CATEGORIES.includes(q.category as typeof CATEGORIES[number])) {
        return `step2: id ${q.id} 缺少有效 category`;
      }
      if (seen2.has(q.id)) return `step2: id ${q.id} 重复`;
      seen2.add(q.id);
    }
    return null;
  };

  const save = async () => {
    const err = validate();
    if (err) { notify.error(err); return; }
    if (!qb) return;
    setSaving(true);
    try {
      await modeltestApi.putQuestions(qb);
      notify.success('题库已保存');
      setOrig(JSON.parse(JSON.stringify(qb)));
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : '保存失败';
      notify.error(msg);
    } finally {
      setSaving(false);
    }
  };

  const reset = async () => {
    if (!dirty) return;
    const ok = await confirm({ title: '丢弃当前修改？', message: '此操作无法撤销，当前所有修改将被还原。' });
    if (ok) setQb(JSON.parse(JSON.stringify(orig)));
  };

  if (!qb) return <p className="text-sm text-gray-500">加载中…</p>;

  const renderGroup = (
    title: string,
    list: Question[],
    setList: (l: Question[]) => void,
    showCat: boolean,
  ) => (
    <section className="space-y-2">
      <div className="flex items-center justify-between">
        <h2 className="text-sm font-medium">{title}</h2>
        <button
          className="rounded border px-2 py-1 text-xs"
          onClick={() =>
            setList([
              ...list,
              { id: '', prompt: '', ...(showCat ? { category: 'general' as const } : {}) },
            ])
          }
        >
          + 新增
        </button>
      </div>
      {list.map((q, idx) => (
        <div key={idx} className="flex items-start gap-2">
          <input
            className="w-32 rounded border px-2 py-1 text-sm"
            placeholder="id"
            value={q.id}
            onChange={(e) => {
              const next = [...list];
              next[idx] = { ...q, id: e.target.value };
              setList(next);
            }}
          />
          {showCat && (
            <select
              className="rounded border px-2 py-1 text-sm"
              value={q.category}
              onChange={(e) => {
                const next = [...list];
                next[idx] = { ...q, category: e.target.value as Question['category'] };
                setList(next);
              }}
            >
              {CATEGORIES.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
          )}
          <textarea
            className="flex-1 rounded border p-1 text-sm"
            rows={2}
            value={q.prompt}
            onChange={(e) => {
              const next = [...list];
              next[idx] = { ...q, prompt: e.target.value };
              setList(next);
            }}
          />
          <button
            className="rounded border px-2 py-1 text-xs text-red-600"
            onClick={() => setList(list.filter((_, i) => i !== idx))}
          >
            删除
          </button>
        </div>
      ))}
    </section>
  );

  return (
    <div className="space-y-6">
      <div className="flex gap-2">
        <button
          className="rounded bg-blue-600 px-3 py-1 text-sm text-white disabled:opacity-50"
          disabled={saving || !dirty}
          onClick={save}
        >
          {saving ? '保存中…' : '保存修改'}
        </button>
        <button
          className="rounded border px-3 py-1 text-sm disabled:opacity-50"
          disabled={!dirty}
          onClick={reset}
        >
          还原
        </button>
      </div>
      {renderGroup(
        'Step 1: 身份认知',
        qb.step1_identity,
        (l) => setQb({ ...qb, step1_identity: l }),
        false,
      )}
      {renderGroup(
        'Step 2: 智力测试',
        qb.step2_intelligence,
        (l) => setQb({ ...qb, step2_intelligence: l }),
        true,
      )}
    </div>
  );
}
