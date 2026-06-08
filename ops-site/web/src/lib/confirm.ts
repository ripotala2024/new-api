export interface ConfirmOptions {
  title: string;
  message: string;
  confirmText?: string;
  cancelText?: string;
  variant?: 'danger' | 'default';
}

type Resolver = (ok: boolean) => void;
type Listener = (options: ConfirmOptions, resolve: Resolver) => void;

let listener: Listener | null = null;

// ConfirmHost 挂载时注册；卸载时清空。
export function registerConfirmListener(fn: Listener | null) {
  listener = fn;
}

export function confirm(options: ConfirmOptions): Promise<boolean> {
  if (!listener) {
    // Host 未挂载兜底：永不静默通过危险操作
    return Promise.resolve(false);
  }
  return new Promise<boolean>((resolve) => listener!(options, resolve));
}
