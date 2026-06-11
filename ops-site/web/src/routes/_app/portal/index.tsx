import { createFileRoute } from '@tanstack/react-router';
import { BrowsePage } from '@/features/portal/BrowsePage';

export const Route = createFileRoute('/_app/portal/')({
  component: BrowsePage,
});
