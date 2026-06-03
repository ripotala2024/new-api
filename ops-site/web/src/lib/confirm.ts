export interface ConfirmOptions {
  title: string
  message: string
  confirmText?: string
  cancelText?: string
}

// TODO: 替换为真实确认框组件（Epic 1-7 填充）
export async function confirm(options: ConfirmOptions): Promise<boolean> {
  return window.confirm(`${options.title}\n\n${options.message}`)
}
