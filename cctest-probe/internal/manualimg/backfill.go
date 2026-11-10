// backfill.go 给缩略图功能上线前就存在的截图补生成缩略图。
//
// 为什么需要这一步：卡面只在缩略图文件存在时才渲染图片块（见
// httpapi 里对 ThumbName 的 Exists 判断）。旧记录的原图在盘上，
// 但没有对应的 .thumb.jpg——不补的话这些组合永远只有一个按钮，
// 而管理员没有「重新生成」入口，只能重新上传一遍原图才能让卡面出图。
//
// 为什么放在启动期而不是读路径上懒生成：读路径是 GET 图片端点，
// 对访客开放。在那里解码并缩放一张最大 5 MiB 的图，等于把一次
// CPU 密集操作挂在匿名请求上，缩略图缺失的组合会被反复触发。
package manualimg

import (
	"context"
	"log/slog"
)

// BackfillSource 是补生成要读的库视图。
//
// 定义成接口而不直接依赖 *store.Store：manualimg 是底层包，
// 反过来 import store 会成环（store 不依赖它，但 httpapi 两个都用）。
type BackfillSource interface {
	// ManualTestImageNames 返回所有记录的「档位、模型、原图文件名」。
	ManualTestImageNames(ctx context.Context) ([][3]string, error)
}

// Backfill 为缺缩略图的记录补生成，返回补成的张数。
//
// 整个过程是尽力而为：任何一条失败只记日志不中断，更不向上返回错误。
// 这是启动路径，为一张历史缩略图让服务起不来是不成比例的——缺的那条
// 退化成「只有按钮」，与补之前一样，不比不做更坏。
func (s *Store) Backfill(ctx context.Context, src BackfillSource, logger *slog.Logger) int {
	rows, err := src.ManualTestImageNames(ctx)
	if err != nil {
		logger.Error("读取人工实测记录失败，跳过缩略图补生成", "err", err)
		return 0
	}

	made := 0
	for _, row := range rows {
		tierID, model, imageName := row[0], row[1], row[2]
		if imageName == "" {
			continue
		}
		// 已有缩略图的跳过。这让 Backfill 可重复执行——每次启动都跑，
		// 稳定态下是一轮纯 stat，不重复解码。
		if s.Exists(ThumbName(tierID, model)) {
			continue
		}
		// 原图不在盘上（库里有记录但文件丢了）就没法补。页面对这种情况
		// 已有「图片文件缺失」的显式状态，这里不必再报错。
		if !s.Exists(imageName) {
			continue
		}

		data, err := s.readImage(imageName)
		if err != nil {
			logger.Error("读取原图失败，跳过该条缩略图",
				"tier", tierID, "model", model, "err", err)
			continue
		}
		if _, err := s.SaveThumb(tierID, model, data); err != nil {
			logger.Error("补生成缩略图失败",
				"tier", tierID, "model", model, "err", err)
			continue
		}
		made++
	}

	if made > 0 {
		logger.Info("补生成人工实测缩略图", "count", made)
	}
	return made
}
