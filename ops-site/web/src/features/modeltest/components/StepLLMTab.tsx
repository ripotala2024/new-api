import { useState } from 'react';
import { notify } from '@/lib/notify';
import { modeltestApi } from '../api';
import type { Judgement, QuestionItem, StepResult, StepRow } from '../types';

// ---------- Types ----------

type Props = {
  sessionId: number;
  stepNo: 1 | 2;
  /** Questions pre-loaded by the parent (step1_identity or step2_intelligence) */
  questions: QuestionItem[];
  /** Allow user to append custom prompts (step1=true, step2=false per spec) */
  allowCustom: boolean;
  /** Current persisted step result (drives UI initial state) */
  initialResult?: StepResult;
  /** Existing step rows from SessionDetail (pre-populated when resuming) */
  existingSteps?: StepRow[];
  /** Called after step result is saved so parent can refresh session */
  onResultUpdate?: () => void;
};

type RowState = {
  question?: QuestionItem;
  customPrompt: string;
  isCustom: boolean;
  loading: boolean;
  step?: StepRow;
  judgement: Judgement;
  judgeNote: string;
  judgeSaving: boolean;
};

// ---------- Helpers ----------

function makeInitialRows(
  questions: QuestionItem[],
  existingSteps: StepRow[],
): RowState[] {
  return questions.map((q, idx) => {
    const existing = existingSteps.find((s) => s.seq === idx + 1);
    return {
      question: q,
      customPrompt: '',
      isCustom: false,
      loading: false,
      step: existing,
      judgement: existing?.judgement ?? 'pending',
      judgeNote: existing?.judge_note ?? '',
      judgeSaving: false,
    };
  });
}

function statusColor(code: number): string {
  if (code >= 200 && code < 300) return 'text-green-700';
  return 'text-red-600';
}

// ---------- Sub-component: single question row ----------

type QuestionRowProps = {
  idx: number;
  row: RowState;
  onCustomPromptChange: (v: string) => void;
  onSend: () => void;
  onJudgementChange: (j: Judgement) => void;
  onJudgeNoteChange: (n: string) => void;
  onSaveJudgement: () => void;
};

function QuestionRow({
  idx,
  row,
  onCustomPromptChange,
  onSend,
  onJudgementChange,
  onJudgeNoteChange,
  onSaveJudgement,
}: QuestionRowProps) {
  const prompt = row.isCustom ? row.customPrompt : (row.question?.prompt ?? '');
  const canSend = !row.loading && prompt.trim().length > 0;

  return (
    <div className="rounded border border-gray-200 bg-white p-4 space-y-3">
      {/* Prompt header */}
      <div className="flex items-start gap-3">
        <span className="mt-1 flex-shrink-0 w-6 h-6 rounded-full bg-blue-100 text-blue-700 text-xs font-semibold flex items-center justify-center">
          {idx + 1}
        </span>
        <div className="flex-1">
          {row.isCustom ? (
            <textarea
              className="w-full rounded border border-gray-300 px-3 py-2 text-sm focus:outline-none focus:ring-1 focus:ring-blue-500"
              rows={3}
              placeholder="输入自定义 prompt…"
              value={row.customPrompt}
              onChange={(e) => onCustomPromptChange(e.target.value)}
            />
          ) : (
            <p className="text-sm text-gray-700 whitespace-pre-wrap">{row.question?.prompt}</p>
          )}
        </div>
      </div>

      {/* Send button + status badge */}
      <div className="flex items-center gap-3 pl-9">
        <button
          type="button"
          disabled={!canSend}
          onClick={onSend}
          aria-label={`发送第 ${idx + 1} 条`}
          className="rounded bg-blue-600 px-3 py-1 text-sm text-white hover:bg-blue-700 disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {row.loading ? '发送中…' : '发送'}
        </button>

        {row.loading && (
          <span className="text-sm text-gray-500">等待响应…</span>
        )}

        {row.step && !row.loading && (
          <span className={`text-xs font-medium ${statusColor(row.step.status_code)}`}>
            {row.step.status_code} · {row.step.latency_ms}ms
          </span>
        )}
      </div>

      {/* Response display */}
      {row.step && (
        <div className="pl-9 space-y-2">
          <div
            className={`rounded border p-3 text-sm whitespace-pre-wrap ${
              row.step.error_message
                ? 'border-red-200 bg-red-50 text-red-700'
                : 'border-green-200 bg-green-50 text-gray-800'
            }`}
          >
            {row.step.error_message
              ? `错误: ${row.step.error_message}`
              : (row.step.response ?? '（无响应内容）')}
          </div>

          {/* Judgement controls */}
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-xs text-gray-500 font-medium">判定：</span>
            {(['pass', 'fail', 'pending'] as Judgement[]).map((j) => (
              <label key={j} className="flex items-center gap-1 text-sm cursor-pointer">
                <input
                  type="radio"
                  name={`judgement-${idx}`}
                  value={j}
                  checked={row.judgement === j}
                  onChange={() => onJudgementChange(j)}
                  className="accent-blue-600"
                />
                <span
                  className={
                    j === 'pass'
                      ? 'text-green-700'
                      : j === 'fail'
                        ? 'text-red-600'
                        : 'text-gray-500'
                  }
                >
                  {j === 'pass' ? '通过' : j === 'fail' ? '失败' : '待定'}
                </span>
              </label>
            ))}
            <input
              type="text"
              placeholder="备注（可选）"
              value={row.judgeNote}
              onChange={(e) => onJudgeNoteChange(e.target.value)}
              className="flex-1 min-w-0 rounded border border-gray-300 px-2 py-1 text-xs focus:outline-none focus:ring-1 focus:ring-blue-500"
            />
            <button
              type="button"
              disabled={row.judgeSaving}
              onClick={onSaveJudgement}
              aria-label={`保存第 ${idx + 1} 条判定`}
              className="rounded bg-gray-700 px-3 py-1 text-xs text-white hover:bg-gray-800 disabled:opacity-50"
            >
              {row.judgeSaving ? '保存中…' : '保存判定'}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

// ---------- Main component ----------

export function StepLLMTab({
  sessionId,
  stepNo,
  questions,
  allowCustom,
  initialResult,
  existingSteps = [],
  onResultUpdate,
}: Props) {
  const [rows, setRows] = useState<RowState[]>(() =>
    makeInitialRows(questions, existingSteps),
  );

  const [stepResult, setStepResult] = useState<'pass' | 'fail' | 'skip'>(
    initialResult === 'pass' || initialResult === 'fail' || initialResult === 'skip'
      ? initialResult
      : 'pass',
  );
  const [stepResultSaving, setStepResultSaving] = useState(false);

  // ---------- Row mutator ----------

  const patchRow = (idx: number, patch: Partial<RowState>) =>
    setRows((rs) => rs.map((r, i) => (i === idx ? { ...r, ...patch } : r)));

  // ---------- Run LLM ----------

  const sendOne = async (idx: number) => {
    const r = rows[idx];
    const prompt = r.isCustom ? r.customPrompt.trim() : (r.question?.prompt ?? '');
    if (!prompt) return;

    patchRow(idx, { loading: true });
    try {
      const res = await modeltestApi.runLLM(sessionId, {
        step_no: stepNo,
        seq: idx + 1,
        question_id: r.question?.id,
        prompt,
      });
      const newStep: StepRow = {
        id: res.data.step_id,
        session_id: sessionId,
        step_no: stepNo,
        seq: idx + 1,
        question_id: r.question?.id,
        prompt,
        response: res.data.response,
        status_code: res.data.status_code,
        latency_ms: res.data.latency_ms,
        error_message: res.data.error_message,
        judgement: 'pending',
        created_at: new Date().toISOString(),
      };
      patchRow(idx, {
        loading: false,
        step: newStep,
        judgement: 'pending',
        judgeNote: '',
      });
    } catch (e: unknown) {
      patchRow(idx, { loading: false });
      const status = (e as { response?: { status?: number } })?.response?.status;
      const msg =
        status === 429
          ? '并发限制 (429)，请稍候再试'
          : ((e as { message?: string })?.message ?? '调用失败');
      notify.error(msg);
    }
  };

  // ---------- Save judgement ----------

  const saveJudgement = async (idx: number) => {
    const r = rows[idx];
    if (!r.step) return;

    patchRow(idx, { judgeSaving: true });
    try {
      await modeltestApi.updateJudgement(r.step.id, {
        judgement: r.judgement,
        judge_note: r.judgeNote || undefined,
      });
      patchRow(idx, {
        judgeSaving: false,
        step: { ...r.step, judgement: r.judgement, judge_note: r.judgeNote || undefined },
      });
      notify.success('判定已保存');
    } catch (e: unknown) {
      patchRow(idx, { judgeSaving: false });
      notify.error((e as { message?: string })?.message ?? '保存判定失败');
    }
  };

  // ---------- Save step result ----------

  const saveStepResult = async () => {
    setStepResultSaving(true);
    try {
      await modeltestApi.updateStepResult(sessionId, {
        step_no: stepNo,
        result: stepResult,
      });
      notify.success('步骤结果已保存');
      onResultUpdate?.();
    } catch (e: unknown) {
      notify.error((e as { message?: string })?.message ?? '保存步骤结果失败');
    } finally {
      setStepResultSaving(false);
    }
  };

  // ---------- Add custom row ----------

  const addCustomRow = () => {
    setRows((rs) => [
      ...rs,
      {
        question: undefined,
        customPrompt: '',
        isCustom: true,
        loading: false,
        step: undefined,
        judgement: 'pending',
        judgeNote: '',
        judgeSaving: false,
      },
    ]);
  };

  // ---------- Render ----------

  const stepLabel = stepNo === 1 ? 'Step 1 身份核验' : 'Step 2 智力测验';

  return (
    <div className="space-y-4">
      <h3 className="text-base font-semibold text-gray-800">{stepLabel}</h3>

      {/* Question rows */}
      {rows.map((r, idx) => (
        <QuestionRow
          key={idx}
          idx={idx}
          row={r}
          onCustomPromptChange={(v) => patchRow(idx, { customPrompt: v })}
          onSend={() => sendOne(idx)}
          onJudgementChange={(j) => patchRow(idx, { judgement: j })}
          onJudgeNoteChange={(n) => patchRow(idx, { judgeNote: n })}
          onSaveJudgement={() => saveJudgement(idx)}
        />
      ))}

      {/* Add custom prompt row (step1 only per allowCustom prop) */}
      {allowCustom && (
        <button
          type="button"
          onClick={addCustomRow}
          className="flex items-center gap-1 text-sm text-blue-600 hover:underline"
        >
          <span>+ 添加自定义 Prompt</span>
        </button>
      )}

      {/* Step result footer */}
      <div className="flex flex-wrap items-center gap-3 rounded border border-gray-200 bg-gray-50 p-4">
        <span className="text-sm font-medium text-gray-700">本步结果：</span>
        {(['pass', 'fail', 'skip'] as const).map((v) => (
          <label key={v} className="flex items-center gap-1 text-sm cursor-pointer">
            <input
              type="radio"
              name={`step-${stepNo}-result`}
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
          disabled={stepResultSaving}
          onClick={saveStepResult}
          className="ml-auto rounded bg-blue-600 px-4 py-1.5 text-sm text-white hover:bg-blue-700 disabled:opacity-50"
        >
          {stepResultSaving ? '保存中…' : '保存本步'}
        </button>
      </div>
    </div>
  );
}
