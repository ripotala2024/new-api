package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// settingsHistoryLimit 是配置变更时间线的取条数。
const settingsHistoryLimit = 20

// settingsView 是配置页的完整视图。
//
// **刻意不含 sk 与 cctest.api_key**：它们是凭据，混进这个结构就等于把它们
// 发给了浏览器。这个结构体本身就是"配置页能看到什么"的边界，新增字段时要
// 照着这条线判断。
//
// target_url 与 availability.base_url 则是只读展示项：两者都不是凭据
// （target_url 本来就从公开的 /api/config 下发），而"这是在探哪个站"是
// 看配置页的人第一个要确认的事。不可改不等于不可见——藏起来只会让人去翻
// 容器里的 probe.yaml。
type settingsView struct {
	QualityByGroup bool `json:"quality_by_group"`
	// Revision 是当前生效的配置版本，0 表示全部用 probe.yaml 初值。
	Revision  int64  `json:"revision"`
	Note      string `json:"note"`
	UpdatedAt int64  `json:"updated_at"`

	// OverrideError 非空表示库里存着的覆盖没能生效（通常是 probe.yaml
	// 改动后覆盖变得不合法），当前跑的是 yaml 初值。页面必须显眼地提示：
	// 否则运维会以为自己的设置还在生效。
	OverrideError string `json:"override_error,omitempty"`

	// TargetURL 是质量检测的目标站，只读。与 availability.base_url
	// （可用性检测站）是两个不同的站。
	TargetURL string `json:"target_url"`

	Schedule     scheduleView       `json:"schedule"`
	Availability availabilityView   `json:"availability"`
	Tiers        []tierSettingsView `json:"tiers"`
	History      []revisionView     `json:"history"`
}

// availabilityView 是可用性段的可调项，每项同样配 *_yaml 兄弟字段。
//
// ProbeTimeout 用整数秒而非 duration 字符串：页面上是数字输入框，
// 而覆盖项（Override.AvailProbeTimeoutSec）本来就用秒。
type availabilityView struct {
	Enabled             bool   `json:"enabled"`
	EnabledYAML         bool   `json:"enabled_yaml"`
	Cron                string `json:"cron"`
	CronYAML            string `json:"cron_yaml"`
	ProbeTimeoutSec     int    `json:"probe_timeout_sec"`
	ProbeTimeoutSecYAML int    `json:"probe_timeout_sec_yaml"`

	FailThreshold        int `json:"fail_threshold"`
	FailThresholdYAML    int `json:"fail_threshold_yaml"`
	RecoverThreshold     int `json:"recover_threshold"`
	RecoverThresholdYAML int `json:"recover_threshold_yaml"`

	// RetentionDays 为 0 表示不清理。与 scheduleView.RetentionDays
	// （只约束公开页回溯范围）不是一回事——这个是真删。
	RetentionDays     int `json:"retention_days"`
	RetentionDaysYAML int `json:"retention_days_yaml"`

	// Concurrency 只读，理由同 scheduleView.Concurrency。
	Concurrency int `json:"concurrency"`

	// BaseURL 只读：换目标站要重新装配探针，不能热改。
	// 展示出来是为了让人在配置页上一眼看到「这是在探哪个站」——
	// 它与质量检测的 target_url 是两个不同的站。
	BaseURL string `json:"base_url"`

	// Groups 是 23 条线路的编辑态。
	Groups []availGroupSettingsView `json:"groups"`
}

// availGroupSettingsView 是配置页上的一个分组。
//
// 只有 Models 可编辑。id / tier / sk / client_profile 只读：前三者是结构
// 与凭据（改了要重新装配探针），后者是目标站策略（改错会让整个分组被
// 上游拒掉）——两种错误在页面上都看不出来。
//
// **sk 不在这里**，与整个 settingsView 的边界一致：凭据不过浏览器。
type availGroupSettingsView struct {
	PublicHidden        bool     `json:"public_hidden"`
	PublicHiddenYAML    bool     `json:"public_hidden_yaml"`
	HiddenModels        []string `json:"hidden_models"`
	HiddenModelsYAML    []string `json:"hidden_models_yaml"`
	TestingDisabled     bool     `json:"testing_disabled"`
	TestingDisabledYAML bool     `json:"testing_disabled_yaml"`
	ExcludedModels      []string `json:"excluded_models"`
	ExcludedModelsYAML  []string `json:"excluded_models_yaml"`
	ID                  string   `json:"id"`
	Tier                string   `json:"tier"`
	Name                string   `json:"name"`
	// ClientProfile 空串表示不需要特殊客户端特征。
	ClientProfile string `json:"client_profile"`

	Models     []string `json:"models"`
	ModelsYAML []string `json:"models_yaml"`

	// Disabled 为 true 表示这条线路已停用：不派发探针，客户侧看板不显示它。
	// 可编辑，与 Models 一样走覆盖热生效。
	Disabled     bool `json:"disabled"`
	DisabledYAML bool `json:"disabled_yaml"`

	// SKMissing 表示该分组当前没有可用的 sk（env 变量已回收）。
	//
	// 只对停用中的分组可能为 true——启用中缺 sk 会被 validateGroups 拒掉，
	// 配置根本加载不出来。页面要据此在"启用"开关上提前警示：否则管理员
	// 打开开关、点保存，才被一句校验错误挡回来，而原因在 env 里。
	//
	// **只报有无，不报值**，与整个 settingsView 的边界一致。
	SKMissing bool `json:"sk_missing"`
}

// scheduleView 的每一项都配一个 *_yaml 兄弟字段。
//
// 这是这类"文件给初值、库为准"设计的经典翻车点：运维改了 probe.yaml、重启、
// 没反应、查不出原因。让 yaml 初值与当前生效值并排显示，覆盖关系就是可见的。
type scheduleView struct {
	DeepCron        string `json:"deep_cron"`
	DeepCronYAML    string `json:"deep_cron_yaml"`
	DeepEnabled     bool   `json:"deep_enabled"`
	DeepEnabledYAML bool   `json:"deep_enabled_yaml"`
	CheckTokenUsage bool   `json:"check_token_usage"`
	// CheckTokenUsageYAML 同上，用于标注"已改过"。
	CheckTokenUsageYAML bool `json:"check_token_usage_yaml"`
	RetentionDays       int  `json:"retention_days"`
	RetentionDaysYAML   int  `json:"retention_days_yaml"`
	PublicEnabled       bool `json:"public_enabled"`
	PublicEnabledYAML   bool `json:"public_enabled_yaml"`

	// Concurrency 只读。并发闸门是固定容量的 channel，热改要换实现。
	Concurrency int `json:"concurrency"`
}

// tierSettingsView 是单个档位的可调项。
type tierSettingsView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	NameYAML string `json:"name_yaml"`

	// Cron 为空表示回落到 schedule.deep.cron 兜底节奏。
	Cron          string `json:"cron"`
	CronYAML      string `json:"cron_yaml"`
	EffectiveCron string `json:"effective_cron"`

	Models     []string `json:"models"`
	ModelsYAML []string `json:"models_yaml"`

	// NextRun 是下次深测的 Unix 秒，0 表示该档当前永不触发（停用或
	// 表达式不可达）。页面据此让"检测已停"这件事看得见。
	NextRun int64 `json:"next_run"`

	// 可用性专属。清单为空是合法状态（该档不做可用性检测），页面要能
	// 把"空"显示出来，否则运维分不清是配空了还是没加载到。

	// AvailabilityCron 为空表示回落到 availability.cron 兜底节奏。
	// 来自 availability.tier_cron，不再是档位自身的字段。
	AvailabilityCron          string `json:"availability_cron"`
	AvailabilityCronYAML      string `json:"availability_cron_yaml"`
	EffectiveAvailabilityCron string `json:"effective_availability_cron"`

	// AvailNextRun 下次可用性探测的 Unix 秒，0 表示永不触发。
	AvailNextRun int64 `json:"avail_next_run"`
}

type revisionView struct {
	ID        int64  `json:"id"`
	Note      string `json:"note"`
	CreatedAt int64  `json:"created_at"`
}

// emptyIfNil 保证切片序列化成 [] 而非 null。
//
// Go 的 nil slice 出 JSON 是 null，而前端对清单做展开（[...list]）与
// .map() 都会在 null 上抛异常——清空可用性清单后刷新配置页会直接白屏。
// 配置里 models 与 default_models 同时为空时，质量清单也会走到这条路径。
//
// 不改 EffectiveAvailabilityModels 的返回值：那里的 nil 正是"未配置"的
// 语义表达，调度器靠它判断是否派发。只在对外序列化这一层兜住。
func emptyIfNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// availabilityViewOf 把当前生效配置与 yaml 基线并排装进视图。
func availabilityViewOf(cur, base config.AvailabilityConfig) availabilityView {
	return availabilityView{
		Enabled:              cur.Enabled,
		EnabledYAML:          base.Enabled,
		Cron:                 cur.Cron,
		CronYAML:             base.Cron,
		ProbeTimeoutSec:      int(cur.ProbeTimeout.Seconds()),
		ProbeTimeoutSecYAML:  int(base.ProbeTimeout.Seconds()),
		FailThreshold:        cur.EffectiveFailThreshold(),
		FailThresholdYAML:    base.EffectiveFailThreshold(),
		RecoverThreshold:     cur.EffectiveRecoverThreshold(),
		RecoverThresholdYAML: base.EffectiveRecoverThreshold(),
		RetentionDays:        cur.EffectiveRetentionDays(),
		RetentionDaysYAML:    base.EffectiveRetentionDays(),
		Concurrency:          cur.Concurrency,
		BaseURL:              cur.BaseURL,
		Groups:               availGroupViews(cur.Groups, base.Groups),
	}
}

// availGroupViews 以**生效配置**为骨架组装分组编辑态，yaml 初值按 id 查。
//
// 以生效配置为骨架而非 yaml：覆盖只能改已存在分组的 models，不能增删
// 分组，故两边的分组集合一致；但万一 yaml 改了而覆盖没跟上，以生效的
// 那份为准才是页面该显示的东西。
func availGroupViews(cur, base []config.Group) []availGroupSettingsView {
	baseByID := make(map[string]config.Group, len(base))
	for _, g := range base {
		baseByID[g.ID] = g
	}

	out := make([]availGroupSettingsView, 0, len(cur))
	for _, g := range cur {
		out = append(out, availGroupSettingsView{
			TestingDisabled:     g.TestingDisabled,
			TestingDisabledYAML: baseByID[g.ID].TestingDisabled,
			ExcludedModels:      emptyIfNil(g.ExcludedModels),
			ExcludedModelsYAML:  emptyIfNil(baseByID[g.ID].ExcludedModels),
			PublicHidden:        g.PublicHidden,
			PublicHiddenYAML:    baseByID[g.ID].PublicHidden,
			HiddenModels:        emptyIfNil(g.HiddenModels),
			HiddenModelsYAML:    emptyIfNil(baseByID[g.ID].HiddenModels),
			ID:                  g.ID,
			Tier:                g.Tier,
			Name:                g.Name,
			ClientProfile:       g.ClientProfile,
			// emptyIfNil：Go nil slice 出 JSON 是 null，而前端对它做
			// [...x] 会抛 "not iterable"。空清单是合法状态（该分组不检测），
			// 必须序列化成 []。
			Models:       emptyIfNil(g.Models),
			ModelsYAML:   emptyIfNil(baseByID[g.ID].Models),
			Disabled:     g.Disabled,
			DisabledYAML: baseByID[g.ID].Disabled,
			// 以生效配置的 sk 判空，而非 yaml 基线：两者在这一项上恒等
			// （sk 不可覆盖），取生效的那份才与"现在能不能探"对齐。
			SKMissing: strings.TrimSpace(g.SK) == "",
		})
	}
	return out
}

// handleGetSettings 返回配置页视图。仅管理员。
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	snap := s.live.Current()
	base := s.live.Base()
	now := time.Now()

	view := settingsView{
		QualityByGroup: snap.Cfg.QualityByGroup,
		Revision:       snap.Revision,
		Note:           snap.Note,
		UpdatedAt:      snap.UpdatedAt,
		OverrideError:  snap.OverrideError,
		TargetURL:      snap.Cfg.QualityTargetURL(),
		Schedule: scheduleView{
			DeepCron:            snap.Cfg.Schedule.Deep.Cron,
			DeepCronYAML:        base.Schedule.Deep.Cron,
			DeepEnabled:         snap.Cfg.Schedule.Deep.Enabled,
			DeepEnabledYAML:     base.Schedule.Deep.Enabled,
			CheckTokenUsage:     snap.Cfg.Schedule.Deep.CheckTokenUsage,
			CheckTokenUsageYAML: base.Schedule.Deep.CheckTokenUsage,
			RetentionDays:       snap.Cfg.Public.RetentionDays,
			RetentionDaysYAML:   base.Public.RetentionDays,
			PublicEnabled:       snap.Cfg.Public.Enabled,
			PublicEnabledYAML:   base.Public.Enabled,
			Concurrency:         snap.Cfg.Schedule.Concurrency,
		},
		Availability: availabilityViewOf(snap.Cfg.Availability, base.Availability),
		Tiers:        make([]tierSettingsView, 0, len(snap.Cfg.Tiers)),
	}

	baseTiers := make(map[string]config.Tier, len(base.Tiers))
	for _, t := range base.Tiers {
		baseTiers[t.ID] = t
	}

	for _, t := range snap.Cfg.Tiers {
		bt := baseTiers[t.ID]
		tv := tierSettingsView{
			ID:            t.ID,
			Name:          t.Name,
			NameYAML:      bt.Name,
			Cron:          t.Cron,
			CronYAML:      bt.Cron,
			EffectiveCron: t.EffectiveCron(snap.Cfg.Schedule.Deep.Cron),
			Models:        emptyIfNil(t.EffectiveModels(snap.Cfg.DefaultModels)),
			ModelsYAML:    emptyIfNil(bt.EffectiveModels(base.DefaultModels)),
		}
		if next, ok := snap.NextRun(t.ID, now); ok {
			tv.NextRun = next.Unix()
		}

		// 节奏改挂 availability.tier_cron；模型清单改挂分组（见 Availability.Groups）。
		tv.AvailabilityCron = snap.Cfg.Availability.TierCron[t.ID]
		tv.AvailabilityCronYAML = base.Availability.TierCron[t.ID]
		tv.EffectiveAvailabilityCron = snap.Cfg.EffectiveAvailabilityCron(t.ID)
		if next, ok := snap.AvailNextRun(t.ID, now); ok {
			tv.AvailNextRun = next.Unix()
		}

		view.Tiers = append(view.Tiers, tv)
	}

	history, err := s.store.SettingsHistory(r.Context(), settingsHistoryLimit)
	if err != nil {
		s.fail(w, "查询配置变更历史", err)
		return
	}
	view.History = make([]revisionView, 0, len(history))
	for _, rev := range history {
		view.History = append(view.History,
			revisionView{ID: rev.ID, Note: rev.Note, CreatedAt: rev.CreatedAt})
	}

	writeJSON(w, http.StatusOK, view)
}

// handleSaveSettings 校验并应用一份配置覆盖。仅管理员。
//
// 校验失败回 400 并原样带上 config 层的错误：那些错误已经点名了具体档位与
// 字段（"档位 tier1 的 cron 无效"），重新包装只会丢掉定位信息。
func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Note     string           `json:"note"`
		Override *config.Override `json:"override"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}
	// nil 覆盖等于"全部回落 yaml 初值"，是合法且有用的操作
	// （配置页上的"恢复初值"按钮）。但要区分"没传 override 字段"
	// 这种大概率是客户端 bug 的情况，故要求显式传 {}。
	if body.Override == nil {
		writeJSONError(w, http.StatusBadRequest, "缺少 override 字段")
		return
	}

	rev, err := s.live.Save(r.Context(), body.Override, body.Note)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"revision": rev.ID,
	})
}
