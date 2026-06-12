import { createFileRoute } from '@tanstack/react-router';
import { ChannelDetailPage } from '@/features/channel/components/ChannelDetailPage';

export const Route = createFileRoute('/_app/channel/$id')({
  component: ChannelDetailRoute,
});

function ChannelDetailRoute() {
  const { id } = Route.useParams();
  const channelId = parseInt(id, 10);

  if (isNaN(channelId)) {
    return (
      <div className="p-6 text-center text-red-600">
        无效的渠道 ID
      </div>
    );
  }

  return <ChannelDetailPage channelId={channelId} />;
}
