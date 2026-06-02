import { useState, Fragment } from 'react';
import type { JobSummary } from '../types';
import { RunsRow } from './RunsRow';

interface Props {
  jobs: JobSummary[];
}

function StatusBadge({ status }: { status: string }) {
  const colors: Record<string, string> = {
    success: 'bg-green-100 text-green-800',
    fail: 'bg-red-100 text-red-800',
    running: 'bg-blue-100 text-blue-800',
  };
  return (
    <span className={`px-2 py-0.5 rounded text-xs font-medium ${colors[status] ?? 'bg-slate-100'}`}>
      {status || '-'}
    </span>
  );
}

function formatRelativeTime(isoDate: string): string {
  const diff = Date.now() - new Date(isoDate).getTime();
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return '刚刚';
  if (mins < 60) return `${mins} 分钟前`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return `${hours} 小时前`;
  return `${Math.floor(hours / 24)} 天前`;
}

export function JobsTable({ jobs }: Props) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  const toggle = (name: string) => setExpanded((prev) => ({ ...prev, [name]: !prev[name] }));

  return (
    <table className="w-full border-collapse">
      <thead>
        <tr className="bg-slate-100 text-left text-sm text-slate-600">
          <th className="px-4 py-3">Job 名</th>
          <th className="px-4 py-3">Schedule</th>
          <th className="px-4 py-3">上次运行</th>
          <th className="px-4 py-3">状态</th>
          <th className="px-4 py-3">连续失败</th>
          <th className="px-4 py-3">操作</th>
        </tr>
      </thead>
      <tbody>
        {jobs.map((job) => (
          <Fragment key={job.name}>
            <tr className="border-b border-slate-200 hover:bg-slate-50">
              <td className="px-4 py-3 font-mono">{job.name}</td>
              <td className="px-4 py-3 font-mono text-sm">{job.schedule}</td>
              <td className="px-4 py-3 text-sm">
                {job.last_run_at ? formatRelativeTime(job.last_run_at) : '-'}
              </td>
              <td className="px-4 py-3">
                <StatusBadge status={job.last_status} />
              </td>
              <td className="px-4 py-3">
                <span className={job.consecutive_failures > 0 ? 'text-red-600 font-bold' : ''}>
                  {job.consecutive_failures}
                </span>
              </td>
              <td className="px-4 py-3">
                <button
                  onClick={() => toggle(job.name)}
                  className="text-blue-600 hover:underline text-sm"
                >
                  {expanded[job.name] ? '收起' : '展开'}
                </button>
              </td>
            </tr>
            {expanded[job.name] && (
              <tr>
                <td colSpan={6} className="p-0">
                  <div className="bg-slate-50 p-4">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="text-slate-500 text-left">
                          <th className="px-4 py-2">开始时间</th>
                          <th className="px-4 py-2">结束时间</th>
                          <th className="px-4 py-2">耗时</th>
                          <th className="px-4 py-2">状态</th>
                          <th className="px-4 py-2">错误信息</th>
                        </tr>
                      </thead>
                      <tbody>
                        <RunsRow jobName={job.name} />
                      </tbody>
                    </table>
                  </div>
                </td>
              </tr>
            )}
          </Fragment>
        ))}
      </tbody>
    </table>
  );
}
