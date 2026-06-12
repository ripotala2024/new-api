// ops-site/web/src/routes/modeltest/questions.tsx
import { createFileRoute } from '@tanstack/react-router';
import { QuestionEditor } from '@/features/modeltest/components/QuestionEditor';

export const Route = createFileRoute('/_app/modeltest/questions')({
  component: () => (
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      <h1 className="text-xl font-semibold">模型测试题库</h1>
      <QuestionEditor />
    </div>
  ),
});
