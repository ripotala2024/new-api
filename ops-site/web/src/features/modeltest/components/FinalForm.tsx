import { useState } from 'react';
import { notify } from '@/lib/notify';
import { modeltestApi } from '../api';
import type { FinalMode, FinalResult, SessionRow, StepResult } from '../types';

// ---------- Types ----------

type Props = {
  session: SessionRow;
  onFinalized?: (result: FinalResult) => void;
};

// ---------- Helpers ----------

function ResultBadge({ v }: { v: StepResult | FinalResult }) {
  const color =
    v === 'pass'
      ? 'bg-green-100 text-green-700'
      : v === 'fail'
        ? 'bg-red-100 text-red-700'
        : 'bg-gray-100 text-gray-600';
  return <span className={`rounded px-1.5 py-0.5 text-xs font-medium ${color}`}>{v}</span>;
}

/** 三步都已 saved（非 pending） */
function allStepsDone(session: SessionRow): boolean {
  return (
    session.step1_result !== 'pending' &&
    session.step2_result !== 'pending' &&
    session.step3_result !== 'pending'
  );
}

// ---------- Component ----------

export function FinalForm({ session, onFinalized }: Props) {
  const [mode, setMode] = useState<FinalMode>(session.final_mode ?? 'auto');
  const [manualResult, setManualResult] = useState<'pass' | 'fail' | 'skip'>(
    session.final_result === 'fail' || session.final_result === 'skip'
      ? session.final_result
      : 'pass',
  );
  const [note, setNote] = useState(session.final_note ?? '');
  const [submitting, setSubmitting] = useState(false);

  const canFinalize = allStepsDone(session);

  const submit = async () => {
    if (!canFinalize) return;
    setSubmitting(true);
    try {
      const resp = await modeltestApi.finalize(session.id, {
        final_mode: mode,
        final_result: mode === 'manual' ? manualResult : undefined,
        final_note: note.trim() || undefined,
      });
      notify.success('已提交综合结论');
      // 后端返回更新后的 SessionRow
      const updated = (resp.data as unknown as SessionRow) ?? null;
      const finalResult: FinalResult = updated?.final_result ?? (mode === 'manual' ? manualResult : 'pass');
      onFinalized?.(finalResult);
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : '提交失败';
      notify.error(msg);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="space-y-4 rounded border border-gray-200 bg-white p-4">
      <h3 className="text-base font-medium text-gray-800">综合结论</h3>

      {/* 三步结果汇总 */}
      <div className="flex flex-wrap items-center gap-3 text-sm text-gray-600">
        <span>
          Step 1: <ResultBadge v={session.step1_result} />
        </span>
        <span>
          Step 2: <ResultBadge v={session.step2_result} />
        </span>
        <span>
          Step 3: <ResultBadge v={session.step3_result} />
        </span>
      </div>

      {/* 未完成提示 */}
      {!canFinalize && (
        <p className="rounded border border-yellow-200 bg-yellow-50 px-3 py-2 text-sm text-yellow-700">
          请先完成所有步骤（Step 1、2、3 均需保存结果）
        </p>
      )}

      {/* 模式选择 */}
      <div className="space-y-2">
        <p className="text-sm font-medium text-gray-700">结论模式</p>
        <div className="flex flex-wrap gap-4 text-sm">
          <label className="flex cursor-pointer items-center gap-1.5">
            <input
              type="radio"
              name="final-mode"
              value="auto"
              checked={mode === 'auto'}
              onChange={() => setMode('auto')}
              aria-label="自动汇总"
            />
            <span>自动汇总（按单步结果）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-1.5">
            <input
              type="radio"
              name="final-mode"
              value="manual"
              checked={mode === 'manual'}
              onChange={() => setMode('manual')}
              aria-label="手动覆盖"
            />
            <span>手动覆盖</span>
          </label>
        </div>
      </div>

      {/* 手动结果选择 */}
      {mode === 'manual' && (
        <div className="space-y-2">
          <p className="text-sm font-medium text-gray-700">手动结果</p>
          <div className="flex gap-4 text-sm">
            <label className="flex cursor-pointer items-center gap-1.5">
              <input
                type="radio"
                name="manual-result"
                value="pass"
                checked={manualResult === 'pass'}
                onChange={() => setManualResult('pass')}
                aria-label="通过"
              />
              <span className="text-green-700">通过</span>
            </label>
            <label className="flex cursor-pointer items-center gap-1.5">
              <input
                type="radio"
                name="manual-result"
                value="fail"
                checked={manualResult === 'fail'}
                onChange={() => setManualResult('fail')}
                aria-label="失败"
              />
              <span className="text-red-700">失败</span>
            </label>
            <label className="flex cursor-pointer items-center gap-1.5">
              <input
                type="radio"
                name="manual-result"
                value="skip"
                checked={manualResult === 'skip'}
                onChange={() => setManualResult('skip')}
                aria-label="跳过"
              />
              <span className="text-gray-500">跳过</span>
            </label>
          </div>
        </div>
      )}

      {/* 备注 */}
      <div className="space-y-1">
        <label htmlFor="final-note" className="text-sm font-medium text-gray-700">
          备注（可选）
        </label>
        <textarea
          id="final-note"
          value={note}
          onChange={(e) => setNote(e.target.value)}
          placeholder="可填写综合结论说明"
          rows={3}
          className="w-full rounded border border-gray-300 px-3 py-2 text-sm outline-none focus:border-blue-500 focus:ring-1 focus:ring-blue-500"
        />
      </div>

      {/* 提交按钮 */}
      <div className="flex justify-end">
        <button
          type="button"
          onClick={submit}
          disabled={!canFinalize || submitting}
          className="rounded bg-blue-600 px-4 py-2 text-sm font-medium text-white hover:bg-blue-700 disabled:cursor-not-allowed disabled:opacity-50"
        >
          {submitting ? '提交中…' : '完成会话'}
        </button>
      </div>
    </div>
  );
}
