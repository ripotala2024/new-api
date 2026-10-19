// Package cron 解析标准 5 字段 cron 表达式并判定某一分钟是否应触发。
//
// # 为什么自己实现
//
// 配置里只用到四种语法：*、数字、*/n、逗号列表、a-b 区间（以及 a-b/n）。
// 为这些拖一个第三方依赖不值当。但 cron 是 bug 高发区，故边界测试写得很密。
//
// # 为什么独立成包
//
// config 需要在启动校验时验证 cron 可解析，scheduler 需要在运行时判定触发。
// 若把解析放在 scheduler 里，config 就要反向依赖 scheduler，而 scheduler
// 本身依赖 config —— 成环。独立成包让两者都单向依赖它。
//
// # 语义约定
//
// 日（day-of-month）与周（day-of-week）同时被限制时取**并集**，这是 POSIX
// cron 的既定行为。与直觉相反，但运维照抄标准表达式时期望的是标准语义。
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 各字段的取值范围。
const (
	minuteMin, minuteMax = 0, 59
	hourMin, hourMax     = 0, 23
	domMin, domMax       = 1, 31
	monthMin, monthMax   = 1, 12
	dowMin, dowMax       = 0, 7 // 7 与 0 同为周日
)

const fieldCount = 5

// Schedule 是解析后的 cron 表达式。各字段是对应取值域上的命中集合。
type Schedule struct {
	minutes  map[int]bool
	hours    map[int]bool
	doms     map[int]bool
	months   map[int]bool
	dows     map[int]bool
	domIsAny bool // 日字段是否为 *，决定日/周取并集还是交集
	dowIsAny bool
}

// Parse 解析 5 字段 cron 表达式：分 时 日 月 周。
func Parse(expr string) (*Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != fieldCount {
		return nil, fmt.Errorf("cron 表达式 %q 需要 %d 个字段，实际 %d 个",
			expr, fieldCount, len(fields))
	}

	minutes, err := parseField(fields[0], minuteMin, minuteMax, "分钟")
	if err != nil {
		return nil, err
	}
	hours, err := parseField(fields[1], hourMin, hourMax, "小时")
	if err != nil {
		return nil, err
	}
	doms, err := parseField(fields[2], domMin, domMax, "日")
	if err != nil {
		return nil, err
	}
	months, err := parseField(fields[3], monthMin, monthMax, "月")
	if err != nil {
		return nil, err
	}
	dows, err := parseField(fields[4], dowMin, dowMax, "周")
	if err != nil {
		return nil, err
	}

	// 7 归一到 0：标准 cron 里两者都表示周日。
	if dows[7] {
		dows[0] = true
	}

	return &Schedule{
		minutes:  minutes,
		hours:    hours,
		doms:     doms,
		months:   months,
		dows:     dows,
		domIsAny: fields[2] == "*",
		dowIsAny: fields[4] == "*",
	}, nil
}

// Due 判定 t 所在的那一分钟是否应触发。秒与纳秒被忽略——调度器按分钟节拍
// 唤醒，同一分钟内多次询问必须得到一致答案。
func (s *Schedule) Due(t time.Time) bool {
	if !s.minutes[t.Minute()] || !s.hours[t.Hour()] || !s.months[int(t.Month())] {
		return false
	}
	return s.dayMatches(t)
}

// dayMatches 实现日/周的 POSIX 并集语义：
// 两者都是 * → 任意日；只有一个被限制 → 按那一个；都被限制 → 并集。
func (s *Schedule) dayMatches(t time.Time) bool {
	domHit := s.doms[t.Day()]
	dowHit := s.dows[int(t.Weekday())]

	switch {
	case s.domIsAny && s.dowIsAny:
		return true
	case s.dowIsAny:
		return domHit
	case s.domIsAny:
		return dowHit
	default:
		return domHit || dowHit
	}
}

// parseField 解析单个字段为命中集合。支持 *、a、a-b、*/n、a-b/n 及其逗号列表。
func parseField(field string, min, max int, name string) (map[int]bool, error) {
	if field == "" {
		return nil, fmt.Errorf("%s字段为空", name)
	}
	out := make(map[int]bool)
	for _, part := range strings.Split(field, ",") {
		if err := applyPart(out, part, min, max, name); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s字段 %q 未匹配任何值", name, field)
	}
	return out, nil
}

// applyPart 把单个列表项（可能带步长）的命中值写入 out。
func applyPart(out map[int]bool, part string, min, max int, name string) error {
	part = strings.TrimSpace(part)
	if part == "" {
		return fmt.Errorf("%s字段含空列表项", name)
	}

	spec, step, err := splitStep(part, name)
	if err != nil {
		return err
	}

	lo, hi, err := parseRange(spec, min, max, name)
	if err != nil {
		return err
	}
	for v := lo; v <= hi; v += step {
		out[v] = true
	}
	return nil
}

// splitStep 拆出 a-b/n 或 */n 的步长，无步长时返回 1。
func splitStep(part, name string) (spec string, step int, err error) {
	spec, stepStr, found := strings.Cut(part, "/")
	if !found {
		return spec, 1, nil
	}
	step, err = strconv.Atoi(stepStr)
	if err != nil {
		return "", 0, fmt.Errorf("%s字段的步长 %q 不是整数", name, stepStr)
	}
	if step < 1 {
		return "", 0, fmt.Errorf("%s字段的步长必须 >= 1，实际 %d", name, step)
	}
	return spec, step, nil
}

// parseRange 解析 *、a 或 a-b，返回闭区间。
func parseRange(spec string, min, max int, name string) (lo, hi int, err error) {
	if spec == "*" {
		return min, max, nil
	}

	loStr, hiStr, isRange := strings.Cut(spec, "-")
	lo, err = strconv.Atoi(loStr)
	if err != nil {
		return 0, 0, fmt.Errorf("%s字段的值 %q 不是整数", name, loStr)
	}
	hi = lo
	if isRange {
		hi, err = strconv.Atoi(hiStr)
		if err != nil {
			return 0, 0, fmt.Errorf("%s字段的区间上界 %q 不是整数", name, hiStr)
		}
		if hi < lo {
			return 0, 0, fmt.Errorf("%s字段的区间 %q 上界小于下界", name, spec)
		}
	}
	if lo < min || hi > max {
		return 0, 0, fmt.Errorf("%s字段的值 %q 超出范围 %d-%d", name, spec, min, max)
	}
	return lo, hi, nil
}
