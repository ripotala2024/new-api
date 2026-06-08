import * as Icons from 'lucide-react';
import { Globe } from 'lucide-react';
import type { PortalLink } from '@/api/portalLinks';

export function PortalCard({ link }: { link: PortalLink }) {
  const iconMap = Icons as unknown as Record<string, React.ComponentType<{ className?: string }>>;
  const Icon = iconMap[link.icon || ''] ?? Globe;
  const target = link.open_mode === 'same_tab' ? '_self' : '_blank';
  const rel = target === '_blank' ? 'noopener noreferrer' : undefined;
  return (
    <a
      href={link.url}
      target={target}
      rel={rel}
      className="flex items-center gap-3 rounded-lg border border-neutral-200 bg-white p-4 transition hover:border-neutral-400 hover:shadow"
    >
      <Icon className="h-6 w-6 text-neutral-600" />
      <span className="text-sm font-medium text-neutral-900">{link.name}</span>
    </a>
  );
}
