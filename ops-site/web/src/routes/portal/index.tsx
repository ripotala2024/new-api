import { createFileRoute } from '@tanstack/react-router';
import { BrowsePage } from '@/features/portal/BrowsePage';

export const Route = createFileRoute('/portal/')({
  component: BrowsePage,
});
