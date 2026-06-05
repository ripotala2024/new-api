import { createFileRoute } from '@tanstack/react-router'
import { AdminPage } from '@/features/portal/AdminPage'

export const Route = createFileRoute('/_admin/portal-links')({
  component: AdminPage,
})
