import { Link } from '@tanstack/react-router';
import { useChannelList, useManualProbe, useRestoreChannel } from '@/api/channel';
import { ProbeStatusBadge, type ProbeStatus } from './ProbeStatusBadge';

/**
 * ChannelListTable - 渠道列表表格组件
 *
 * 显示所有渠道及其探活状态，支持手动探活和恢复操作
 */

export function ChannelListTable() {
  const { data: channels, isLoading, error } = useChannelList();
  const manualProbe = useManualProbe();
  const restoreChannel = useRestoreChannel();

  const handleProbe = (channelId: number) => {
    manualProbe.mutate(channelId);
  };

  const handleRestore = (channelId: number) => {
    restoreChannel.mutate(channelId);
  };

  if (isLoading) {
    return <div className="p-6 text-center">加载中...</div>;
  }

  if (error) {
    return (
      <div className="p-6 text-center text-red-600">
        加载失败: {error instanceof Error ? error.message : '未知错误'}
      </div>
    );
  }

  if (!channels || channels.length === 0) {
    return <div className="p-6 text-center text-gray-500">暂无渠道数据</div>;
  }

  return (
    <div className="overflow-x-auto">
      <table className="min-w-full divide-y divide-gray-200">
        <thead className="bg-gray-50">
          <tr>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              ID
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              名称
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              类型
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              状态
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              探活状态
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              最后探活时间
            </th>
            <th className="px-6 py-3 text-right text-xs font-medium text-gray-500 uppercase tracking-wider">
              操作
            </th>
          </tr>
        </thead>
        <tbody className="bg-white divide-y divide-gray-200">
          {channels.map((channel) => {
            const isDisabled = channel.status === 'disabled';
            const isProbePending = manualProbe.isPending;
            const isRestorePending = restoreChannel.isPending;

            return (
              <tr key={channel.id} className="hover:bg-gray-50">
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-900">
                  {channel.id}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm font-medium">
                  <Link
                    to="/channel/$id"
                    params={{ id: String(channel.id) }}
                    className="text-blue-600 hover:text-blue-800 hover:underline"
                  >
                    {channel.name}
                  </Link>
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">
                  {channel.type}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm">
                  <span
                    className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${
                      isDisabled
                        ? 'bg-gray-100 text-gray-800'
                        : 'bg-green-100 text-green-800'
                    }`}
                  >
                    {isDisabled ? '已禁用' : '正常'}
                  </span>
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm">
                  {channel.last_probe_status ? (
                    <ProbeStatusBadge
                      status={channel.last_probe_status as ProbeStatus}
                    />
                  ) : (
                    <span className="text-gray-400">未探活</span>
                  )}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">
                  {channel.last_probe_ts
                    ? new Date(channel.last_probe_ts).toLocaleString('zh-CN')
                    : '-'}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-right text-sm font-medium">
                  <div className="flex justify-end gap-2">
                    <button
                      onClick={() => handleProbe(channel.id)}
                      disabled={isProbePending}
                      className="text-blue-600 hover:text-blue-800 disabled:text-gray-400 disabled:cursor-not-allowed"
                    >
                      {isProbePending ? '探活中...' : '手动探活'}
                    </button>
                    {isDisabled && (
                      <button
                        onClick={() => handleRestore(channel.id)}
                        disabled={isRestorePending}
                        className="text-green-600 hover:text-green-800 disabled:text-gray-400 disabled:cursor-not-allowed"
                      >
                        {isRestorePending ? '恢复中...' : '恢复'}
                      </button>
                    )}
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
