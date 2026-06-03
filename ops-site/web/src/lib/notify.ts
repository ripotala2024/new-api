import { toast } from 'sonner'

export const notify = {
  success: (msg: string) => {
    toast.success(msg, {
      duration: 3000,
      position: 'top-right',
    })
  },

  error: (msg: string) => {
    toast.error(msg, {
      duration: 4000,
      position: 'top-right',
    })
  },

  warning: (msg: string) => {
    toast.warning(msg, {
      duration: 1500,
      position: 'top-right',
    })
  },

  info: (msg: string) => {
    toast.info(msg, {
      duration: 3000,
      position: 'top-right',
    })
  },
}
