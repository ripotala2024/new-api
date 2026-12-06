/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'

import type { TraceQueryResponse, TraceListParams } from './types'

/**
 * Fetch trace records.
 *
 * 必须走 `@/lib/api` 而不是裸 `fetch`：鉴权是内存里的
 * `Authorization: Bearer <accessToken>`（见 `lib/auth-session.ts` 的
 * `getCommonHeaders`），不是 cookie。裸 `fetch` 一个头都不带，
 * `/api/traces` 走 `middleware.UserAuth()`，于是恒定 401 ——
 * 页面只会显示一句笼统的失败，查不出原因。
 */
export async function fetchTraces(
  params: TraceListParams
): Promise<TraceQueryResponse> {
  // 只透传有值的字段：后端按参数存在与否决定过滤维度，
  // 传空串会被当成「按空名称过滤」而不是「不过滤」。
  const query: Record<string, string | number> = {}
  if (params.token_id) query.token_id = params.token_id
  if (params.token_name) query.token_name = params.token_name
  if (params.token_key) query.token_key = params.token_key
  if (params.session_id) query.session_id = params.session_id
  if (params.start_time) query.start_time = params.start_time
  if (params.end_time) query.end_time = params.end_time
  if (params.limit) query.limit = params.limit

  const res = await api.get('/api/traces', { params: query })
  return res.data as TraceQueryResponse
}

/**
 * Download one raw trace file.
 *
 * 同样不能用 `window.open(url)`：新开的导航请求带不上内存里的
 * Authorization 头。取 blob 再用 object URL 触发下载。
 *
 * 参数名必须是 `file` 且路由是 `/api/traces/download` —— 与
 * `router/api-router.go` 注册的 `DownloadTraceFile` 一致。
 * 此处曾写成 `/api/trace/download?path=`，两处都不匹配，下载从未成功过。
 */
export async function downloadTraceFile(objectKey: string): Promise<void> {
  const res = await api.get('/api/traces/download', {
    params: { file: objectKey },
    responseType: 'blob',
  })
  const url = URL.createObjectURL(res.data as Blob)
  try {
    const link = document.createElement('a')
    link.href = url
    // 对象键含目录层级，取末段做文件名；缺末段时给个可识别的兜底，
    // 否则浏览器会用一串随机名存盘。
    link.download = objectKey.split('/').pop() || 'trace.jsonl'
    document.body.appendChild(link)
    link.click()
    link.remove()
  } finally {
    URL.revokeObjectURL(url)
  }
}
