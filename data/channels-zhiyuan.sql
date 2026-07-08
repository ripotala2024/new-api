-- 灵妙AI-智源站 业务站 - 初始占位渠道配置
-- 生成时间: 2026-07-08
-- 说明: 每个分组一条占位渠道，key/base_url/models 需在后台手工配置

BEGIN;

-- 清空现有渠道数据
TRUNCATE public.channels RESTART IDENTITY CASCADE;
TRUNCATE public.abilities RESTART IDENTITY CASCADE;

-- 插入占位渠道（status=2 手动禁用，防止误路由）
INSERT INTO public.channels (type, key, status, name, "group", created_time, base_url, models, priority, weight, auto_ban)
VALUES
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属1-AWS', '1-CC专属1-AWS', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属1-专用', '1-CC专属1-专用', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属1-专用Anthropic直连', '1-CC专属1-专用Anthropic直连', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属1-官网Key', '1-CC专属1-官网Key', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属1-稳定性强', '1-CC专属1-稳定性强', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属2-CC专用', '1-CC专属2-CC专用', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属2-稳定性适中', '1-CC专属2-稳定性适中', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属3-单独通道', '1-CC专属3-单独通道', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-CC专属3-特价', '1-CC专属3-特价', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-Claude专属-测试', '1-Claude专属-测试', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-Claude专属1-AWS直连', '1-Claude专属1-AWS直连', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-1-Claude专属5-优惠通道', '1-Claude专属5-优惠通道', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-2-Gemini专用1-稳定', '2-Gemini专用1-稳定', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-2-Gemini专用2-普通', '2-Gemini专用2-普通', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-3-OpenAI专用1-优质', '3-OpenAI专用1-优质', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-3-OpenAI专用2-普通', '3-OpenAI专用2-普通', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-3-OpenAI专用3-特价', '3-OpenAI专用3-特价', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-4-内测通道', '4-内测通道', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-4-固定通道分组', '4-固定通道分组', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-5-企业级国产大模型', '5-企业级国产大模型', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-5-企业级国产大模型-优质', '5-企业级国产大模型-优质', extract(epoch from now())::bigint, '', '', 0, 0, 1),
  (1, 'PLACEHOLDER', 2, '灵妙AI-智源站-5-企业级国产大模型-特殊政策', '5-企业级国产大模型-特殊政策', extract(epoch from now())::bigint, '', '', 0, 0, 1);

COMMIT;

-- 后续操作：
-- 1. 在后台编辑每条渠道，配置真实的 key/base_url/models
-- 2. 保存时系统会自动生成 abilities 表数据
-- 3. 修改 status=1 启用渠道
