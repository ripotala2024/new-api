export type AlertKind = 'balance' | 'degrade' | 'custom'

export type DegradeAction = 'disable' | 'alert' | 'noop'

export type AlertDestination = {
  configured: boolean
  hint?: string
  webhook_env?: string
  secret_env?: string
  secret_configured?: boolean
  active: boolean
  note?: string
  fallback?: string
  purposes?: string[]
}

export type AlertSource = {
  id: string
  title: string
  detail: string
  channel?: string
}

export type AlertStatusResponse = {
  shared: AlertDestination
  errmon: AlertDestination
  billing: AlertDestination
  sources: AlertSource[]
}

export type WebhookHintResponse = {
  hint: string
}

export type AlertPreviewPayload =
  | {
      kind: 'balance'
      target: string
      balance: number
      threshold: number
    }
  | {
      kind: 'degrade'
      rule_name: string
      channel_id: number
      actual: number
      action: DegradeAction
    }
  | {
      kind: 'custom'
      markdown: string
    }

export type AlertSendPayload = AlertPreviewPayload & {
  webhook?: string
  secret?: string
}

export type AlertPreviewResponse = {
  markdown: string
}

export type AlertSendResponse = {
  ok: boolean
  markdown: string
}

export type SessionSendRecord = {
  id: number
  sentAt: number
  kind: AlertKind
  targetChannel: string
  ok: boolean
  error?: string
  markdown: string
}
