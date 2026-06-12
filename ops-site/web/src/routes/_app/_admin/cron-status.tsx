import { createFileRoute } from '@tanstack/react-router';
import { useQuery } from '@tanstack/react-query';
import { RefreshCw } from 'lucide-react';
import { fetchCronJobs } from '@/features/cron/api';
import { JobsTable } from '@/features/cron/components/JobsTable';
import { SelfCheckCards } from '@/features/admin/components/SelfCheckCards';
import { PageHeader } from '@/components/composite/PageHeader';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';

export const Route = createFileRoute('/_app/_admin/cron-status')({
  component: CronStatusPage,
});

function CronStatusPage() {
  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ['cron-jobs'],
    queryFn: fetchCronJobs,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

  const jobs = data?.data.items ?? [];
  const failingCount = jobs.filter((j) => j.consecutive_failures >= 1).length;

  return (
    <div className="max-w-6xl mx-auto">
      <PageHeader
        title="Cron 任务状态"
        subtitle="ops-site 自检与周期任务运行情况（每 30 秒自动刷新，tab 在前台时）"
        actions={
          <Button variant="secondary" onClick={() => refetch()} disabled={isFetching}>
            <RefreshCw className="h-4 w-4" />{isFetching ? '刷新中…' : '刷新'}
          </Button>
        }
      />

      {/* ops-site 自身健康自检（原 /dashboard 内容） */}
      <div className="mb-6">
        <SelfCheckCards />
      </div>

      <div className="flex gap-6 mb-6">
        <div className="flex items-center gap-2 bg-white px-4 py-3 rounded-lg border border-slate-200">
          <span className="font-medium">{jobs.length} 个 Job</span>
        </div>
        {failingCount > 0 ? (
          <div className="flex items-center gap-2 bg-red-50 px-4 py-3 rounded-lg border border-red-200">
            <span className="font-medium text-red-700">{failingCount} 个失败中</span>
          </div>
        ) : (
          <div className="flex items-center gap-2 bg-green-50 px-4 py-3 rounded-lg border border-green-200">
            <span className="font-medium text-green-700">全部正常</span>
          </div>
        )}
      </div>

      <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
        {isLoading ? (
          <div className="space-y-2 p-4">
            {Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-10 w-full" />)}
          </div>
        ) : error ? (
          <EmptyState variant="error" message="加载 cron 状态失败" onRetry={() => refetch()} />
        ) : jobs.length === 0 ? (
          <EmptyState message="暂无注册的 Cron Job" />
        ) : (
          <JobsTable jobs={jobs} />
        )}
      </div>
    </div>
  );
}
