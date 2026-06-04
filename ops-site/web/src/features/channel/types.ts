// web/src/features/channel/types.ts

export interface ChannelDetailResponse {
  system: SystemMetadata | null
  upstream: UpstreamMetadata | null
  last_probe_ts: string | null
}

export interface SystemMetadata {
  id: number
  name: string
  type: number
  base_url: string
  models: string[]
  group: string
  priority: number
  weight: number
}

export interface UpstreamMetadata {
  models: string[]
  region: string
  rate_limit: RateLimitInfo | null
}

export interface RateLimitInfo {
  rpm: number | null
  tpm: number | null
  concurrent: number | null
}
