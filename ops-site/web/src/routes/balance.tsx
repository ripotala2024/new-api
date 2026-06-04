import { createFileRoute } from '@tanstack/react-router';
import { BalancePage } from '../features/balance/BalancePage';

export const Route = createFileRoute('/balance')({
  component: BalancePage,
});
