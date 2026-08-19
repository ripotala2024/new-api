/*
Copyright (C) 2025 QuantumNous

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

/**
 * 判断「会话轨迹」入口是否对当前用户可见。
 *
 * 判定 = 全局开关 AND 用户级开关，与后端 controller.traceQueryAllowed 同口径，
 * 管理员不例外（轨迹含会话正文，用户级关闭即视为未授权采集）。
 *
 * 兜底方向与后端相反是有意的：前端不确定就不给入口，避免出现
 * 「有入口但一直 403」的坏组合。
 *
 * @param {Object} user - UserContext 的 user 对象，可能为 undefined/null。
 *   其 setting 字段是后端返回的原始 JSON 字符串，也可能已被解析成对象。
 * @returns {boolean} true 表示入口可见
 */
export function isTraceVisible(user) {
  // 全局开关：helpers/data.js 以 String(data.enable_trace === true) 写入。
  if (localStorage.getItem('enable_trace') !== 'true') {
    return false;
  }

  if (!user) {
    return false;
  }

  const raw = user.setting;
  if (!raw) {
    return false;
  }

  // setting 在不同调用路径下可能是字符串或已解析的对象，两种都要吃下。
  let setting = raw;
  if (typeof raw === 'string') {
    try {
      setting = JSON.parse(raw);
    } catch (e) {
      // 解析不了按不可见处理，fail-closed。
      return false;
    }
  }

  // 严格判 === true：后端默认 false，缺键即不可见。
  return setting?.record_trace === true;
}
