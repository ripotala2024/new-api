import { useEffect, useState } from 'react';
import { Copy, Eye, EyeOff } from 'lucide-react';
import { modeltestApi } from '@/features/modeltest/api';
import { notify } from '@/lib/notify';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';

interface RevealKeyDialogProps {
  sessionId: number;
  open: boolean;
  onClose: () => void;
}

// 明文 API Key 的安全展示：默认打码 + 显隐切换 + 复制按钮。
// 之前用 toast 弹明文：会进通知队列、停留时间不可控、截图/录屏直接泄露——
// 与后端特意用 POST 取明文（避免进访问日志）的设计相悖。
export function RevealKeyDialog({ sessionId, open, onClose }: RevealKeyDialogProps) {
  const [apiKey, setApiKey] = useState<string | null>(null);
  const [validUntil, setValidUntil] = useState('');
  const [show, setShow] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // 打开时按需取明文；关闭即清除本地副本
  useEffect(() => {
    if (!open) {
      setApiKey(null);
      setShow(false);
      setError(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    modeltestApi
      .revealKey(sessionId)
      .then((r) => {
        if (cancelled) return;
        setApiKey(r.data.api_key);
        setValidUntil(r.data.valid_until);
      })
      .catch((e: unknown) => {
        if (!cancelled) setError((e as Error)?.message ?? '获取明文 Key 失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, sessionId]);

  const handleCopy = async () => {
    if (!apiKey) return;
    try {
      await navigator.clipboard.writeText(apiKey);
      notify.success('已复制到剪贴板');
    } catch {
      notify.error('复制失败，请点击「显示」后手动选择复制');
    }
  };

  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) onClose() }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>明文 API Key</DialogTitle>
        </DialogHeader>

        {loading ? (
          <Skeleton className="h-10 w-full" />
        ) : error ? (
          <p className="text-sm text-red-600">{error}</p>
        ) : apiKey ? (
          <div className="space-y-3">
            <div className="flex items-center gap-2">
              <code className="flex-1 break-all rounded-md border border-slate-200 bg-slate-50 px-3 py-2 font-mono text-sm text-slate-900">
                {show ? apiKey : '•'.repeat(24)}
              </code>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => setShow((v) => !v)}
                aria-label={show ? '隐藏明文' : '显示明文'}
              >
                {show ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </Button>
              <Button type="button" size="sm" onClick={handleCopy}>
                <Copy className="h-4 w-4" />复制
              </Button>
            </div>
            <p className="text-xs text-slate-500">
              有效期至 {validUntil}。明文仅在本弹窗内展示，关闭即清除，不会出现在通知或日志中。
            </p>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
