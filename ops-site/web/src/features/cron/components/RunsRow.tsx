import { useQuery } from '@tanstack/react-query';
import { fetchCronRuns } from '../api';
import type { CronRun } from '../types';

interface Props {
  jobName: string;
}

function StatusBadge({ status }: { status: string }) {
  const colors: Record<string, string> = {
    success: 'bg-green-100 text-green-800',
    fail: 'bg-red-100 text-red-800',
    running: 'bg-blue-100 text-blue-800',
  };
  return (
    <span className={`px-2 py-0.5 rounded text-xs font-medium ${colors[status] ?? 'bg-slate-100'}`}>
      {status}
    </span>
  );
}

export function RunsRow({ jobName }: Props) {
  const { data, isLoading, error } = useQuery({
    queryKey: ['cron-runs', jobName],
    queryFn: () => fetchCronRuns(jobName, 20, 0),
  });

  if (isLoading) return <tr><td colSpan={5} className="p-4 text-slate-500">加载中...</td></tr>;
  if (error) return <tr><td colSpan={5} className="p-4 text-red-500">加载失败</td></tr>;

  const runs = data?.data.items ?? [];
  if (runs.length === 0) {
    return <tr><td colSpan={5} className="p-4 text-slate-500">暂无运行记录</td></tr>;
  }

  return (
    <>
      {runs.map((run: CronRun) => (
        <tr key={run.id} className="bg-slate-50 text-sm">
          <td className="px-4 py-2 font-mono">{new Date(run.started_at).toLocaleString()}</td>
          <td className="px-4 py-2 font-mono">
            {run.finished_at ? new Date(run.finished_at).toLocaleString() : '-'}
          </td>
          <td className="px-4 py-2">
            {run.finished_at
              ? `${new Date(run.finished_at).getTime() - new Date(run.started_at).getTime()} ms`
              : '-'}
          </td>
          <td className="px-4 py-2">
            <StatusBadge status={run.status} />
          </td>
          <td className="px-4 py-2 max-w-xs">
            {run.err_msg ? (
              <details className="cursor-pointer">
                <summary className="truncate text-red-600">{run.err_msg.slice(0, 50)}</summary>
                <pre className="mt-2 text-xs whitespace-pre-wrap bg-slate-100 p-2 rounded">
                  {run.err_msg}
                </pre>
              </details>
            ) : (
              '-'
            )}
          </td>
        </tr>
      ))}
    </>
  );
}
