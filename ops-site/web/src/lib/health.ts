import { BASE_PATH } from './env';

export interface OpsHealth {
  data: { mode: string; version: string };
}

/**
 * 获取 ops-site 自身健康状态。
 *
 * 必须走 ${BASE_PATH}/health 而非裸 /health：
 * 同域反代部署下（生产默认形态），nginx 把 /ops/* 转给 ops-site Go 进程，
 * 裸 /health 会落到主站根路径，返回主站健康状态甚至 404。
 *
 * 不带 Authorization 头：/health 是公开探活端点，加头反而触发主站鉴权链。
 */
export async function getOpsHealth(): Promise<OpsHealth | null> {
  const r = await fetch(`${BASE_PATH}/health`);
  return r.ok ? ((await r.json()) as OpsHealth) : null;
}
