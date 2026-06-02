import { createFileRoute } from '@tanstack/react-router';
import { useQuery } from '@tanstack/react-query';
import { fetchCronJobs } from '../../features/cron/api';
import { JobsTable } from '../../features/cron/components/JobsTable';
import { notify } from '../../lib/notify';

export const Route = createFileRoute('/_admin/cron-status')({
  component: CronStatusPage,
});

function CronStatusPage() {
  const { data, isLoading, error } = useQuery({
    queryKey: ['cron-jobs'],
    queryFn: fetchCronJobs,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  if (error) {
    notify.error('加载 cron 状态失败');
  }

  const jobs = data?.data.items ?? [];
  const failingCount = jobs.filter((j) => j.consecutive_failures >= 1).length;

  return (
    <div className="min-h-screen bg-slate-50 p-8">
      <div className="max-w-6xl mx-auto">
        <h1 className="text-2xl font-bold text-slate-900 mb-6">Cron 任务状态</h1>

        <div className="flex gap-6 mb-6">
          <div className="flex items-center gap-2 bg-white px-4 py-3 rounded-lg border border-slate-200">
            <span className="text-slate-500">📋</span>
            <span className="font-medium">{jobs.length} 个 Job</span>
          </div>
          {failingCount > 0 ? (
            <div className="flex items-center gap-2 bg-red-50 px-4 py-3 rounded-lg border border-red-200">
              <span className="text-red-500">⚠️</span>
              <span className="font-medium text-red-700">{failingCount} 个失败中</span>
            </div>
          ) : (
            <div className="flex items-center gap-2 bg-green-50 px-4 py-3 rounded-lg border border-green-200">
              <span className="text-green-500">✅</span>
              <span className="font-medium text-green-700">全部正常</span>
            </div>
          )}
        </div>

        <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
          {isLoading ? (
            <div className="p-8 text-center text-slate-500">加载中...</div>
          ) : jobs.length === 0 ? (
            <div className="p-8 text-center text-slate-500">暂无注册的 Cron Job</div>
          ) : (
            <JobsTable jobs={jobs} />
          )}
        </div>

        <p className="mt-4 text-xs text-slate-400">每 30 秒自动刷新（tab 在前台时）</p>
      </div>
    </div>
  );
}
