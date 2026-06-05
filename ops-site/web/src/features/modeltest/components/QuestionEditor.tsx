// ops-site/web/src/features/modeltest/components/QuestionEditor.tsx
import { useEffect, useMemo, useState } from 'react';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import { modeltestApi } from '../api';
import type { QuestionBankResponse, QuestionItem, UpdateQuestionsPayload } from '../types';

const CATEGORIES = ['math', 'logic', 'code', 'chinese', 'general'] as const;
type Category = (typeof CATEGORIES)[number];

// Local row type with stable client-only key for React reconciliation.
// _key never crosses the API boundary; stripped before submit and excluded
// from the dirty comparison.
type ItemRow = QuestionItem & { _key: string };

interface BankRows {
  step1_identity: ItemRow[];
  step2_intelligence: ItemRow[];
  step3_output_control: ItemRow[];
}

let keyCounter = 0;
function nextKey(): string {
  keyCounter += 1;
  return `row-${keyCounter}`;
}

function withKeys(items: QuestionItem[]): ItemRow[] {
  return items.map((q) => ({ ...q, _key: nextKey() }));
}

function bankWithKeys(bank: QuestionBankResponse): BankRows {
  return {
    step1_identity: withKeys(bank.step1_identity),
    step2_intelligence: withKeys(bank.step2_intelligence),
    step3_output_control: withKeys(bank.step3_output_control),
  };
}

function stripKey(row: ItemRow): QuestionItem {
  const { _key: _key, ...rest } = row;
  void _key;
  return rest;
}

function bankWithoutKeys(bank: BankRows): QuestionBankResponse {
  return {
    step1_identity: bank.step1_identity.map(stripKey),
    step2_intelligence: bank.step2_intelligence.map(stripKey),
    step3_output_control: bank.step3_output_control.map(stripKey),
  };
}

// Blank row for a new question. step2 must initialise category so the
// <select> stays controlled.
function blankRow(showCat: boolean): ItemRow {
  return showCat
    ? { id: '', prompt: '', category: 'general', _key: nextKey() }
    : { id: '', prompt: '', _key: nextKey() };
}

export function QuestionEditor() {
  const [orig, setOrig] = useState<QuestionBankResponse | null>(null);
  const [qb, setQb] = useState<BankRows | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    modeltestApi
      .getQuestions()
      .then((r) => {
        const data = r.data;
        setOrig(JSON.parse(JSON.stringify(data)));
        setQb(bankWithKeys(data));
      })
      .catch(() => {
        notify.error('题库加载失败');
      });
  }, []);

  // Memoised dirty: compares the API-shape (no _key) and only re-serialises
  // when orig or qb actually changes.
  const dirty = useMemo(() => {
    if (!orig || !qb) return false;
    return JSON.stringify(orig) !== JSON.stringify(bankWithoutKeys(qb));
  }, [orig, qb]);

  const validate = (rows: BankRows): string | null => {
    const seen1 = new Set<string>();
    for (const q of rows.step1_identity) {
      if (!q.id.trim() || !q.prompt.trim()) return 'step1: id 与 prompt 必填';
      if (seen1.has(q.id)) return `step1: id ${q.id} 重复`;
      seen1.add(q.id);
    }
    const seen2 = new Set<string>();
    for (const q of rows.step2_intelligence) {
      if (!q.id.trim() || !q.prompt.trim()) return 'step2: id 与 prompt 必填';
      if (!q.category || !CATEGORIES.includes(q.category as Category)) {
        return `step2: id ${q.id} 缺少有效 category`;
      }
      if (seen2.has(q.id)) return `step2: id ${q.id} 重复`;
      seen2.add(q.id);
    }
    const seen3 = new Set<string>();
    for (const q of rows.step3_output_control) {
      if (!q.id.trim() || !q.prompt.trim()) return 'step3: id 与 prompt 必填';
      if (seen3.has(q.id)) return `step3: id ${q.id} 重复`;
      seen3.add(q.id);
    }
    return null;
  };

  const save = async () => {
    if (!qb) return;
    const err = validate(qb);
    if (err) { notify.error(err); return; }
    setSaving(true);
    try {
      const stripped = bankWithoutKeys(qb);
      const payload: UpdateQuestionsPayload = stripped;
      await modeltestApi.updateQuestions(payload);
      notify.success('题库已保存');
      setOrig(JSON.parse(JSON.stringify(stripped)));
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : '保存失败';
      notify.error(msg);
    } finally {
      setSaving(false);
    }
  };

  const reset = async () => {
    if (!dirty || !orig) return;
    const ok = await confirm({
      title: '丢弃当前修改？',
      message: '此操作无法撤销，当前所有修改将被还原。',
    });
    if (ok) setQb(bankWithKeys(orig));
  };

  if (!qb) return <p className="text-sm text-gray-500">加载中…</p>;

  const renderGroup = (
    title: string,
    list: ItemRow[],
    setList: (l: ItemRow[]) => void,
    showCat: boolean,
  ) => (
    <section className="space-y-2">
      <div className="flex items-center justify-between">
        <h2 className="text-sm font-medium">{title}</h2>
        <button
          className="rounded border px-2 py-1 text-xs"
          onClick={() => setList([...list, blankRow(showCat)])}
        >
          + 新增
        </button>
      </div>
      {list.map((q, idx) => (
        <div key={q._key} className="flex items-start gap-2">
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
              value={q.category ?? 'general'}
              onChange={(e) => {
                const next = [...list];
                next[idx] = { ...q, category: e.target.value as Category };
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
      {renderGroup(
        'Step 3: 输出控制',
        qb.step3_output_control,
        (l) => setQb({ ...qb, step3_output_control: l }),
        false,
      )}
    </div>
  );
}
