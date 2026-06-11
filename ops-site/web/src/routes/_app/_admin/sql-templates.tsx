import { createFileRoute } from '@tanstack/react-router';
import { EmptyState } from '@/components/composite/EmptyState';

export const Route = createFileRoute('/_app/_admin/sql-templates')({
  component: SqlTemplatesPage,
});

function SqlTemplatesPage() {
  return (
    <EmptyState
      variant="empty"
      message="SQL 模板（建设中）：只读 SQL 模板浏览，W1 范围交付"
    />
  );
}
