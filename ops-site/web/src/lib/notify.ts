export const notify = {
  error: (msg: string) => {
    const el = document.createElement('div');
    el.textContent = msg;
    el.style.cssText = 'position:fixed;top:16px;right:16px;z-index:9999;background:#ef4444;color:#fff;padding:12px 16px;border-radius:8px;font-size:14px;';
    document.body.appendChild(el);
    setTimeout(() => el.remove(), 4000);
  },
  success: (msg: string) => {
    const el = document.createElement('div');
    el.textContent = msg;
    el.style.cssText = 'position:fixed;top:16px;right:16px;z-index:9999;background:#22c55e;color:#fff;padding:12px 16px;border-radius:8px;font-size:14px;';
    document.body.appendChild(el);
    setTimeout(() => el.remove(), 3000);
  },
};
