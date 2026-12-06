package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type Token struct {
	Id                 int     `json:"id"`
	UserId             int     `json:"user_id" gorm:"index"`
	Key                string  `json:"key" gorm:"type:varchar(128);uniqueIndex"`
	Status             int     `json:"status" gorm:"default:1"`
	Name               string  `json:"name" gorm:"index" `
	CreatedTime        int64   `json:"created_time" gorm:"bigint"`
	AccessedTime       int64   `json:"accessed_time" gorm:"bigint"`
	ExpiredTime        int64   `json:"expired_time" gorm:"bigint;default:-1"` // -1 means never expired
	RemainQuota        int     `json:"remain_quota" gorm:"default:0"`
	UnlimitedQuota     bool    `json:"unlimited_quota"`
	ModelLimitsEnabled bool    `json:"model_limits_enabled"`
	ModelLimits        string  `json:"model_limits" gorm:"type:text"`
	AllowIps           *string `json:"allow_ips" gorm:"default:''"`
	UsedQuota          int     `json:"used_quota" gorm:"default:0"` // used quota
	Group              string  `json:"group" gorm:"default:''"`
	CrossGroupRetry    bool    `json:"cross_group_retry"` // 跨分组重试，仅auto分组有效
	// AutoGroups（上游）与 Groups（我方）是两套独立能力，消费方不同，故并存：
	//   AutoGroups: 令牌级 auto 分组快照，供 GetRequestAutoGroups 在 TokenGroup=="auto" 时使用
	//   Groups:     手动多分组路由的有序候选，供 channel_select 在 TokenGroup!="auto" 时使用
	AutoGroups        string `json:"-" gorm:"type:text"`
	Groups            string `json:"groups" gorm:"type:text"` // 有序可用分组 JSON 数组，顺序即路由优先级；不变式：非空时 groups[0] == Group（由 NormalizeGroups 保证）
	SmartRouteEnabled bool   `json:"smart_route_enabled"`     // 智能路由开关：控制多分组令牌的跨组行为。true=组内渠道耗尽后跨到下一个支持该模型的分组降级重试；false=锁定首个匹配分组，组内耗尽即返回错误
	DeptId            int    `json:"dept_id" gorm:"type:int;default:0;index"`
	DeptName          string `json:"dept_name" gorm:"-"`
	Username          string `json:"username" gorm:"-"`
	Remark            string `json:"remark" gorm:"type:varchar(200);default:''"`
	TraceDisabled     bool   `json:"trace_disabled" gorm:"default:false"` // 是否关闭该令牌的新会话轨迹采集
	// 管理员令牌策略字段（仅 RoleAdminUser 及以上可写；零值即未启用）
	RPMLimit            int            `json:"rpm_limit" gorm:"default:0"`
	ChannelRouteEnabled bool           `json:"channel_route_enabled" gorm:"default:false"`
	ChannelRouteId      int            `json:"channel_route_id" gorm:"default:0"`
	DeletedAt           gorm.DeletedAt `gorm:"index"`
	// 允许用此令牌查询所属用户的额度；新建令牌默认开启，已有令牌升级后保持关闭
	AllowUserQuotaQuery bool   `json:"allow_user_quota_query"`
	CacheExpiresAt      int64  `json:"-" gorm:"-"`
	CacheMAC            string `json:"-" gorm:"-"`
}

func (token *Token) GetAutoGroups() ([]string, error) {
	if token.AutoGroups == "" {
		return nil, nil
	}
	var groups []string
	if err := common.UnmarshalJsonStr(token.AutoGroups, &groups); err != nil {
		return nil, err
	}
	return groups, nil
}

func (token *Token) SetAutoGroups(groups []string) error {
	if len(groups) == 0 {
		token.AutoGroups = ""
		return nil
	}
	data, err := common.Marshal(groups)
	if err != nil {
		return err
	}
	token.AutoGroups = string(data)
	return nil
}

func (token *Token) Clean() {
	token.Key = ""
}

// NormalizeGroups 建立不变式：Group 非空时 Groups[0] == Group。
//
// 规则（deduped = Groups 保序去重剔空后的结果）：
//  1. Group 非空且不在 deduped 中 → 插入 deduped 首位
//  2. deduped 非空 → Group = deduped[0]
//  3. deduped 为空且 Group 非空 → deduped = [Group]
//  4. 两者皆空 → 保持皆空（无分组，跟随用户默认分组）
//
// 副作用仅限内存字段（Group / Groups），是否持久化由调用方决定。幂等。
func (token *Token) NormalizeGroups() {
	groups := token.GetGroupsList()

	// 保序去重并剔除空串，避免脏数据中的重复项干扰首位判断
	deduped := make([]string, 0, len(groups)+1)
	seen := make(map[string]bool, len(groups)+1)
	for _, g := range groups {
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		deduped = append(deduped, g)
	}

	// 规则 1 与规则 3 合流：Group 未被吸纳时插入首位；deduped 为空时自然得到 [Group]
	if token.Group != "" && !seen[token.Group] {
		deduped = append([]string{token.Group}, deduped...)
	}

	// 规则 4
	if len(deduped) == 0 {
		token.Groups = ""
		return
	}

	// 规则 2
	token.Group = deduped[0]

	encoded, err := common.Marshal(deduped)
	if err != nil {
		// 序列化失败时保留原 Groups，避免把已有配置写成空串
		common.SysLog("failed to marshal token groups: " + err.Error())
		return
	}
	token.Groups = string(encoded)
}

// GetGroupsList 解析 Groups JSON 数组；空或非法返回空切片。
func (token *Token) GetGroupsList() []string {
	result := make([]string, 0)
	if token.Groups == "" {
		return result
	}
	if err := common.Unmarshal([]byte(token.Groups), &result); err != nil {
		return make([]string, 0)
	}
	return result
}

func MaskTokenKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return strings.Repeat("*", len(key))
	}
	if len(key) <= 8 {
		return key[:2] + "****" + key[len(key)-2:]
	}
	return key[:4] + "**********" + key[len(key)-4:]
}

func (token *Token) GetFullKey() string {
	return token.Key
}

func (token *Token) GetMaskedKey() string {
	return MaskTokenKey(token.Key)
}

func (token *Token) GetIpLimits() []string {
	// delete empty spaces
	//split with \n
	ipLimits := make([]string, 0)
	if token.AllowIps == nil {
		return ipLimits
	}
	cleanIps := strings.ReplaceAll(*token.AllowIps, " ", "")
	if cleanIps == "" {
		return ipLimits
	}
	ips := strings.SplitSeq(cleanIps, "\n")
	for ip := range ips {
		ip = strings.TrimSpace(ip)
		ip = strings.ReplaceAll(ip, ",", "")
		if ip != "" {
			ipLimits = append(ipLimits, ip)
		}
	}
	return ipLimits
}

func GetAllUserTokens(userId int, startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	var err error
	err = DB.Where("user_id = ?", userId).Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	return tokens, err
}

// sanitizeLikePattern 校验并清洗用户输入的 LIKE 搜索模式。
// 规则：
//  1. 转义 ! 和 _（使用 ! 作为 ESCAPE 字符，兼容 MySQL/PostgreSQL/SQLite）
//  2. 连续的 % 合并为单个 %
//  3. 最多允许 2 个 %
//  4. 含 % 时（模糊搜索），去掉 % 后关键词长度必须 >= 2
//  5. 不含 % 时按精确匹配
func sanitizeLikePattern(input string) (string, error) {
	// 1. 先转义 ESCAPE 字符 ! 自身，再转义 _
	//    使用 ! 而非 \ 作为 ESCAPE 字符，避免 MySQL 中反斜杠的字符串转义问题
	input = strings.ReplaceAll(input, "!", "!!")
	input = strings.ReplaceAll(input, `_`, `!_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}

	// 5. 无 % 时，精确全匹配
	return input, nil
}

func validateLikePattern(input string) error {
	// 1. 连续的 % 直接拒绝
	if strings.Contains(input, "%%") {
		return common.NewMessage("The search pattern cannot contain consecutive % wildcards")
	}

	// 2. 统计 % 数量，不得超过 2
	count := strings.Count(input, "%")
	if count > 2 {
		return common.NewMessage("The search pattern can contain at most 2 % wildcards")
	}

	// 3. 含 % 时，去掉 % 后关键词长度必须 >= 2
	if count > 0 {
		stripped := strings.ReplaceAll(input, "%", "")
		if len(stripped) < 2 {
			return common.NewMessage("Fuzzy search keywords must be at least 2 characters long")
		}
	}

	return nil
}

const searchHardLimit = 100

func SearchUserTokens(userId int, keyword string, token string, offset int, limit int) (tokens []*Token, total int64, err error) {
	// model 层强制截断
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	if token != "" {
		token = strings.TrimPrefix(token, "sk-")
	}

	// 超量用户（令牌数超过上限）只允许精确搜索，禁止模糊搜索
	maxTokens := operation_setting.GetMaxUserTokens()
	hasFuzzy := strings.Contains(keyword, "%") || strings.Contains(token, "%")
	if hasFuzzy {
		count, err := CountUserTokens(userId)
		if err != nil {
			common.SysLog(common.LogText("failed to count user tokens: %s", err.Error()))
			return nil, 0, common.NewMessage("Failed to get the token count")
		}
		if int(count) > maxTokens {
			return nil, 0, common.NewMessage("Token count exceeds the limit. Only exact search is allowed, do not use the % wildcard")
		}
	}

	baseQuery := DB.Model(&Token{}).Where("user_id = ?", userId)

	// 非空才加 LIKE 条件，空则跳过（不过滤该字段）
	if keyword != "" {
		keywordPattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}
	if token != "" {
		tokenPattern, err := sanitizeLikePattern(token)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where(commonKeyCol+" LIKE ? ESCAPE '!'", tokenPattern)
	}

	// 先查匹配总数（用于分页，受 maxTokens 上限保护，避免全表 COUNT）
	err = baseQuery.Limit(maxTokens).Count(&total).Error
	if err != nil {
		common.SysError(common.LogText("failed to count search tokens: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search tokens")
	}

	// 再分页查数据
	err = baseQuery.Order("id desc").Offset(offset).Limit(limit).Find(&tokens).Error
	if err != nil {
		common.SysError(common.LogText("failed to search tokens: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search tokens")
	}
	return tokens, total, nil
}

func ValidateUserToken(key string) (token *Token, err error) {
	if key == "" {
		return nil, ErrTokenNotProvided
	}
	token, err = GetTokenByKey(key, false)
	if err == nil {
		if token.Status == common.TokenStatusExhausted ||
			token.Status == common.TokenStatusExpired ||
			token.Status != common.TokenStatusEnabled {
			return token, ErrTokenInvalid
		}
		if token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
			if !common.RedisEnabled {
				token.Status = common.TokenStatusExpired
				err := token.SelectUpdate()
				if err != nil {
					common.SysLog(common.LogText("failed to update token status%s", err.Error()))
				}
			}
			return token, ErrTokenInvalid
		}
		if !token.UnlimitedQuota && token.RemainQuota <= 0 {
			if !common.RedisEnabled {
				token.Status = common.TokenStatusExhausted
				err := token.SelectUpdate()
				if err != nil {
					common.SysLog(common.LogText("failed to update token status%s", err.Error()))
				}
			}
			return token, ErrTokenInvalid
		}
		return token, nil
	}
	common.SysLog(common.LogText("ValidateUserToken: failed to get token: %s", err.Error()))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
}

func GetTokenByIds(id int, userId int) (*Token, error) {
	if id == 0 || userId == 0 {
		return nil, common.NewMessage("Token ID or user ID is empty")
	}
	token := Token{Id: id, UserId: userId}
	var err error = nil
	err = DB.First(&token, "id = ? and user_id = ?", id, userId).Error
	return &token, err
}

func GetTokenById(id int) (*Token, error) {
	if id == 0 {
		return nil, errors.New("token id is empty")
	}
	token := Token{Id: id}
	var err error = nil
	err = DB.First(&token, "id = ?", id).Error
	return &token, err
}

func GetTokenByKey(key string, fromDB bool) (token *Token, err error) {
	if !fromDB && common.RedisEnabled {
		// Try Redis first
		token, err := cacheGetTokenByKey(key)
		if err == nil {
			return token, nil
		}
		// Don't return error - fall through to DB
	}
	token = &Token{}
	if err = DB.Where(commonKeyCol+" = ?", key).First(token).Error; err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		// 用数据库快照初始化或修复元数据，Lua 保留正在使用的额度计数。
		// 初始化失败不影响本次读取。
		if initialized, cacheErr := cacheInitToken(*token); cacheErr != nil {
			common.SysLog(common.LogText("failed to init token cache: %s", cacheErr.Error()))
		} else if initialized == 2 && !fromDB {
			if refreshed, readErr := cacheGetTokenByKey(key); readErr == nil {
				return refreshed, nil
			}
		}
	}
	return token, nil
}

func (token *Token) Insert() error {
	var err error
	err = DB.Create(token).Error
	return err
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (token *Token) Update() (err error) {
	// 缓存侧改用上游的 fence 机制：cacheSetToken/cacheDeleteToken 已被上游删除，
	// 新设计是「写库前失效缓存并设置 fence」，防止并发读者把过期快照写回缓存。
	// 这同时取代了我方原来的 defer 回填逻辑（回填的目的——避免用旧额度快照覆盖
	// 缓存——由 fence + cacheInitToken 只填冷哈希共同保证）。
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog(common.LogText("failed to invalidate token cache before update: %s", cacheErr.Error()))
	}
	// 白名单刻意不含 remain_quota（与上游不同）：余额是并发热字段（扣费走
	// increase/decreaseTokenQuota 的原子增量），若在此整值覆盖，会把「读表单 →
	// 管理员填写 → 保存」窗口内发生的扣费全部抹掉，造成少扣费。余额调整必须走
	// AdjustTokenQuota。该约束由 TestTokenUpdate_DoesNotOverwriteRemainQuota 锁定。
	// 其余为两侧字段并集：auto_groups/allow_user_quota_query 来自上游，
	// groups/dept_id/remark/rpm_limit/channel_route_*/smart_route_enabled 为我方。
	return DB.Model(token).Select("name", "status", "expired_time", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry",
		"auto_groups", "allow_user_quota_query", "groups", "dept_id", "remark", "trace_disabled",
		"rpm_limit", "channel_route_enabled", "channel_route_id", "smart_route_enabled").Updates(token).Error
}

func (token *Token) SelectUpdate() (err error) {
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog(common.LogText("failed to invalidate token cache before status update: %s", cacheErr.Error()))
	}
	// This can update zero values
	return DB.Model(token).Select("accessed_time", "status").Updates(token).Error
}

func (token *Token) Delete() (err error) {
	// 保留我方部门额度回滚：删除令牌时要把它已用的额度从部门累计里扣回，
	// 上游无此能力（无部门概念）。
	if token.DeptId > 0 && token.UsedQuota > 0 {
		_ = UpdateTokenDeptUsedQuota(token.DeptId, -token.UsedQuota)
		if common.RedisEnabled {
			_ = cacheIncrTokenDeptUsedQuota(token.DeptId, -int64(token.UsedQuota))
		}
	}
	// 缓存失效改用上游 fence（cacheDeleteToken 已被上游删除）。
	if cacheErr := invalidateTokenCacheForMutation(token.Key); cacheErr != nil {
		common.SysLog(common.LogText("failed to invalidate token cache before delete: %s", cacheErr.Error()))
	}
	return DB.Delete(token).Error
}

func (token *Token) IsModelLimitsEnabled() bool {
	return token.ModelLimitsEnabled
}

func (token *Token) GetModelLimits() []string {
	if token.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(token.ModelLimits, ",")
}

func (token *Token) GetModelLimitsMap() map[string]bool {
	limits := token.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func DisableModelLimits(tokenId int) error {
	token, err := GetTokenById(tokenId)
	if err != nil {
		return err
	}
	token.ModelLimitsEnabled = false
	token.ModelLimits = ""
	return token.Update()
}

func DeleteTokenById(id int, userId int) (err error) {
	// Why we need userId here? In case user want to delete other's token.
	if id == 0 || userId == 0 {
		return common.NewMessage("Token ID or user ID is empty")
	}
	token := Token{Id: id, UserId: userId}
	err = DB.Where(token).First(&token).Error
	if err != nil {
		return err
	}
	return token.Delete()
}

func IncreaseTokenQuota(tokenId int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	batched := common.BatchUpdateEnabled
	// A failed synchronous database write must not schedule a cache credit.
	if !batched {
		if err := increaseTokenQuota(tokenId, quota); err != nil {
			return err
		}
	}
	if common.RedisEnabled {
		gopool.Go(func() {
			// 守卫式增量：哈希不存在时跳过，由下次读取从数据库水合，
			// 绝不创建只有配额字段的残缺哈希。
			if _, err := cacheApplyTokenQuotaDelta(tokenId, key, int64(quota)); err != nil {
				common.SysLog(common.LogText("failed to increase token quota: %s", err.Error()))
			}
		})
	}
	if batched {
		addNewRecord(BatchUpdateTypeTokenQuota, tokenId, quota)
	}
	return nil
}

func increaseTokenQuota(id int, quota int) (err error) {
	err = DB.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]any{
			"remain_quota":  gorm.Expr("remain_quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota - ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	).Error
	return err
}

func DecreaseTokenQuota(id int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	batched := common.BatchUpdateEnabled
	if !batched {
		if err := decreaseTokenQuota(id, quota); err != nil {
			return err
		}
	}
	if common.RedisEnabled {
		gopool.Go(func() {
			if _, err := cacheApplyTokenQuotaDelta(id, key, int64(-quota)); err != nil {
				common.SysLog(common.LogText("failed to decrease token quota: %s", err.Error()))
			}
		})
	}
	if batched {
		addNewRecord(BatchUpdateTypeTokenQuota, id, -quota)
	}
	return nil
}

func decreaseTokenQuota(id int, quota int) (err error) {
	err = DB.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	).Error
	return err
}

// getTokenQuotaFields 直读数据库中的权威额度值，绕过缓存。
func getTokenQuotaFields(id int) (remainQuota int, usedQuota int, err error) {
	var row struct {
		RemainQuota int `gorm:"column:remain_quota"`
		UsedQuota   int `gorm:"column:used_quota"`
	}
	err = DB.Model(&Token{}).Select("remain_quota", "used_quota").
		Where("id = ?", id).Take(&row).Error
	return row.RemainQuota, row.UsedQuota, err
}

// TokenQuotaAdjustResult 描述一次余额调整的前后值，供审计日志记录真实变化量。
type TokenQuotaAdjustResult struct {
	Before int
	After  int
	Delta  int
}

// TokenQuotaAdjustmentLimit keeps the manual token balance limit aligned
// with the controller and the JavaScript-safe wallet domain.
func TokenQuotaAdjustmentLimit() int {
	if common.QuotaPerUnit <= 0 || math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) {
		return 0
	}
	limit, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(1_000_000_000).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	if err != nil {
		return common.MaxWalletQuota
	}
	return limit
}

// AdjustTokenQuota changes only the durable remaining quota, never used_quota.
// The read, guarded increment and receipt are in one row-lock transaction:
// concurrent billing cannot be attributed to this adjustment's audit record.
// Redis synchronization remains post-commit; pending cache reservations are
// not part of the durable receipt and require separate reconciliation tests.
func AdjustTokenQuota(id int, key string, delta int) (TokenQuotaAdjustResult, error) {
	var receipt TokenQuotaAdjustResult
	if id <= 0 || delta == 0 || delta > common.MaxWalletQuota || delta < -common.MaxWalletQuota {
		return receipt, errors.New("令牌调整额度无效")
	}
	limit := TokenQuotaAdjustmentLimit()
	if limit <= 0 {
		return receipt, errors.New("令牌额度配置无效")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var token Token
		if err := lockForUpdate(tx).Select("id", commonKeyCol, "remain_quota", "unlimited_quota").First(&token, id).Error; err != nil {
			return err
		}
		if token.Key != key || token.UnlimitedQuota {
			return errors.New("令牌身份或额度模式已变化，请刷新后重试")
		}
		before := token.RemainQuota
		if before < -common.MaxWalletQuota || before > common.MaxWalletQuota {
			return errors.New("令牌原始余额超出有效范围")
		}
		if delta < 0 && before < -delta {
			return errors.New("令牌余额不足，无法扣减！")
		}
		if delta > 0 && before > limit-delta {
			return errors.New("令牌余额超过允许上限")
		}
		after := before + delta
		// In addition to the row lock, guard the exact observed snapshot.
		// SQLite uses its single-writer transaction instead of FOR UPDATE.
		res := tx.Model(&Token{}).
			Where("id = ? AND remain_quota = ? AND unlimited_quota = ?", id, before, false).
			Where(commonKeyCol+" = ?", key).
			Update("remain_quota", gorm.Expr("remain_quota + ?", delta))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("令牌余额或身份已变化，请刷新后重试")
		}
		receipt = TokenQuotaAdjustResult{Before: before, After: after, Delta: delta}
		return nil
	})
	if err != nil {
		return TokenQuotaAdjustResult{}, err
	}

	// Preserve the upstream mutation fence. Never overwrite a hot cache
	// with a snapshot or turn a committed SQL update into a retryable error.
	// Redis/pre-consume/batch consistency is a separate acceptance gate.
	if common.RedisEnabled && key != "" {
		if err := invalidateTokenCacheForMutation(key); err != nil {
			common.SysLog("failed to invalidate token cache after quota adjust: " + err.Error())
		}
	}
	return receipt, nil
}

// CountUserTokens returns total number of tokens for the given user, used for pagination
func CountUserTokens(userId int) (int64, error) {
	var total int64
	err := DB.Model(&Token{}).Where("user_id = ?", userId).Count(&total).Error
	return total, err
}

// BatchDeleteTokens 删除指定用户的一组令牌，返回成功删除数量
func BatchDeleteTokens(ids []int, userId int) (int, error) {
	if len(ids) == 0 {
		return 0, common.NewMessage("Token IDs cannot be empty")
	}

	tx := DB.Begin()

	var tokens []Token
	if err := tx.Where("user_id = ? AND id IN (?)", userId, ids).Find(&tokens).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if err := invalidateTokensCache(tokens); err != nil {
		common.SysLog(common.LogText("failed to invalidate token cache before batch delete: %s", err.Error()))
	}

	if err := tx.Where("user_id = ? AND id IN (?)", userId, ids).Delete(&Token{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}

	// 更新分组 UsedQuota
	groupQuotaDeltas := make(map[int]int)
	for _, t := range tokens {
		if t.DeptId > 0 && t.UsedQuota > 0 {
			groupQuotaDeltas[t.DeptId] += t.UsedQuota
		}
	}
	for groupId, delta := range groupQuotaDeltas {
		_ = UpdateTokenDeptUsedQuota(groupId, -delta)
		if common.RedisEnabled {
			_ = cacheIncrTokenDeptUsedQuota(groupId, -int64(delta))
		}
	}

	if err := tx.Commit().Error; err != nil {
		return 0, err
	}

	return len(tokens), nil
}

func GetTokenKeysByIds(ids []int, userId int) ([]Token, error) {
	var tokens []Token
	err := DB.Select("id", commonKeyCol).
		Where("user_id = ? AND id IN (?)", userId, ids).
		Find(&tokens).Error
	return tokens, err
}

// GetTokenKeysByIdsForAdmin 管理员跨用户批量获取令牌密钥（不带 userId 约束）。
// Reason: "所有令牌"页面的复制场景需要绕过归属校验；同时返回 user_id/name 以便审计日志记录归属人。
func GetTokenKeysByIdsForAdmin(ids []int) ([]Token, error) {
	var tokens []Token
	err := DB.Select("id", commonKeyCol, "user_id", "name").
		Where("id IN (?)", ids).
		Find(&tokens).Error
	return tokens, err
}

// InvalidateUserTokensCache 清理指定用户所有令牌在 Redis 中的缓存，
// 配合 InvalidateUserCache 使用，可在用户被禁用/删除时立即阻断其令牌的请求。
// 下一次请求将从数据库重新加载令牌及用户状态，从而立即识别出被禁用的用户。
func InvalidateUserTokensCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	var tokens []Token
	if err := DB.Unscoped().
		Select("id", commonKeyCol).
		Where("user_id = ?", userId).
		Find(&tokens).Error; err != nil {
		return err
	}
	return invalidateTokensCache(tokens)
}

func invalidateTokensCache(tokens []Token) error {
	if !common.RedisEnabled {
		return nil
	}
	var firstErr error
	for _, t := range tokens {
		if t.Key == "" {
			continue
		}
		if err := invalidateTokenCacheForMutation(t.Key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// AdminTokenSearchParams 管理员全局搜索令牌的参数
type AdminTokenSearchParams struct {
	Keyword  string // 令牌名 LIKE（复用 sanitizeLikePattern）
	Token    string // 密钥精确/前缀
	Username string // 用户名 LIKE（join users 表）
	Status   *int   // nil=不过滤，非 nil 按状态筛选
	Group    string // 分组精确匹配
}

// GetAllTokensForAdmin 查询所有用户的令牌，不带 userId 过滤，按 id desc
func GetAllTokensForAdmin(startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	return tokens, err
}

// CountAllTokens 统计所有令牌总数
func CountAllTokens() (int64, error) {
	var count int64
	err := DB.Model(&Token{}).Count(&count).Error
	return count, err
}

// SearchAllTokensForAdmin 管理员多维搜索所有用户令牌
// 支持按 keyword(令牌名) / token(密钥) / username(用户名) / status / group 搜索
func SearchAllTokensForAdmin(params AdminTokenSearchParams, offset int, limit int) ([]*Token, int64, error) {
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	if params.Token != "" {
		params.Token = strings.TrimPrefix(params.Token, "sk-")
	}

	baseQuery := DB.Model(&Token{})

	// 按用户名搜索：先查 users 表得到 userId 列表，再 WHERE user_id IN (...)
	if params.Username != "" {
		usernamePattern, err := sanitizeLikePattern(params.Username)
		if err != nil {
			return nil, 0, err
		}
		var userIds []int
		err = DB.Table("users").Where("username LIKE ? ESCAPE '!'", usernamePattern).Pluck("id", &userIds).Error
		if err != nil {
			common.SysLog("failed to search users by username: " + err.Error())
			return nil, 0, errors.New("查询用户失败")
		}
		if len(userIds) == 0 {
			return []*Token{}, 0, nil
		}
		baseQuery = baseQuery.Where("user_id IN ?", userIds)
	}

	// 令牌名 LIKE
	if params.Keyword != "" {
		keywordPattern, err := sanitizeLikePattern(params.Keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}

	// 密钥 LIKE（复用现有 SearchUserTokens 的逻辑）
	if params.Token != "" {
		tokenPattern, err := sanitizeLikePattern(params.Token)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where(commonKeyCol+" LIKE ? ESCAPE '!'", tokenPattern)
	}

	// 状态过滤
	if params.Status != nil {
		baseQuery = baseQuery.Where("status = ?", *params.Status)
	}

	// 同时匹配优先级 1 的 Group 与 Groups 中的任一完整分组名。
	// Groups 是 JSON 数组文本，匹配带引号的 JSON 字符串可避免 "vip" 误命中 "vip-plus"。
	if params.Group != "" {
		encodedGroup, err := common.Marshal(params.Group)
		if err != nil {
			return nil, 0, err
		}
		groupPattern := string(encodedGroup)
		groupPattern = strings.ReplaceAll(groupPattern, "!", "!!")
		groupPattern = strings.ReplaceAll(groupPattern, "%", "!%")
		groupPattern = strings.ReplaceAll(groupPattern, "_", "!_")
		baseQuery = baseQuery.Where(
			"("+commonGroupCol+" = ? OR groups LIKE ? ESCAPE '!')",
			params.Group,
			"%"+groupPattern+"%",
		)
	}

	// 统计总数
	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	var tokens []*Token
	err := baseQuery.Order("id desc").Limit(limit).Offset(offset).Find(&tokens).Error
	return tokens, total, err
}

// DeleteTokenByIdForAdmin 管理员跨用户删除令牌（不带 userId 约束）
func DeleteTokenByIdForAdmin(id int) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	// 先取出 token 以便清理缓存
	token, err := GetTokenById(id)
	if err != nil {
		return err
	}
	if err := DB.Delete(&Token{}, id).Error; err != nil {
		return err
	}
	if token.Key != "" {
		// cacheDeleteToken 已被上游删除，改用 fence 版失效。
		_ = invalidateTokenCacheForMutation(token.Key)
	}
	return nil
}
