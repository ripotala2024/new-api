package errmon

// 事件详情的聚合查询：受影响用户、独立调用、渠道事实。
// 供详情页三视角 Tab 消费；与 store.go 分离以控制单文件规模。

import (
	"context"
	"database/sql"
	"strings"
)

// EventUserStat 是事件内单个受影响用户的汇总，用于详情页「影响了哪些用户」。
type EventUserStat struct {
	Username   string `json:"username"`
	TokenNames string `json:"token_names"` // 该用户在本事件用过的令牌名（去重后逗号拼接）
	LogCount   int64  `json:"log_count"`
	CallCount  int64  `json:"call_count"`
	FirstSeen  int64  `json:"first_seen"`
	LastSeen   int64  `json:"last_seen"`
}

// EventCall 是事件内一次独立调用（去重 request_id）的汇总。
// 详情页 Tab①/② 以调用为行，展开后再用 request_id 去 logaggr 查跨站链路。
type EventCall struct {
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	StationID         string `json:"station_id"`
	// SrcLogID 是该次调用首条日志的**上游**日志 ID（error_log.src_log_id，非本地主键）。
	// 与 /logs 接口的同名字段同源，前端凭它取回完整日志行打开详情弹窗。
	SrcLogID    int64  `json:"src_log_id"`
	Username    string `json:"username"`
	TokenName   string `json:"token_name"`
	IP          string `json:"ip"`
	ModelName   string `json:"model_name"`
	ChannelName string `json:"channel_name"`
	StatusCode  int    `json:"status_code"`
	Content     string `json:"content"`
	Attempts    int64  `json:"attempts"` // 该 request_id 下的报错日志条数（同站重试）
	FirstSeen   int64  `json:"first_seen"`
	LastSeen    int64  `json:"last_seen"`
}

// ListEventCalls 按 request_id 聚合事件内的独立调用，分页返回，不分用户。
// 同一 request_id 下的多条日志是同站重试，合并为一行并记 attempts，不重复计调用。
// 空 request_id 的日志无法归成调用（上游未记录），单独成行以免丢失证据。
//
// 早先按触发用户分「同用户 / 其他用户」两档，是为了配合已删除的「当前用户合并」Tab。
// 合并键取消用户维度后，一个事件就是一处故障的全部受影响面，按用户切开反而要
// 来回对照两张表才能看全，故统一返回。
// 分页而非全量：单个事件的调用可达数百上千条（实测有 684 条的），
// 一次全拉前端要渲染同样多的 DOM 行，首屏明显变慢。
// total 单独 COUNT，供前端显示总数与判断是否有下一页。
//
// reqID 非空时按 request_id / upstream_request_id 子串筛选。
func (s *Store) ListEventCalls(
	ctx context.Context, eventID int64, reqID string, page, pageSize int,
) ([]EventCall, int64, error) {
	if page < 1 {
		page = 1
	}
	// request_id 子串筛选。两个 ID 都比对：运维手里的单号有时是上游那个，
	// 分不清是哪种也能查到。子串而非等值——只记得片段就能定位。
	// 该条件必须同时进下面的 COUNT 与取数，且都作用在 GROUP BY 之前，
	// 否则 total 与实际翻出的行数对不上，会多出空白页。
	filter, fargs := "", []any{}
	if reqID = strings.TrimSpace(reqID); reqID != "" {
		filter = ` AND (request_id LIKE ? ESCAPE '\' OR upstream_request_id LIKE ? ESCAPE '\')`
		like := "%" + escapeLike(reqID) + "%"
		fargs = []any{like, like}
	}

	// 独立调用数 = 不同 request_id 的个数。与下方取数用同一个 GROUP BY request_id，
	// 口径必须一致（含空 request_id 归成一组），否则总数与翻页出的行数对不上。
	var total int64
	countArgs := append([]any{eventID}, fargs...)
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (SELECT request_id FROM error_log
		   WHERE event_id=?`+filter+` GROUP BY request_id)`, countArgs...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}

	// MIN(id) 定位该次调用的首条日志（本地主键单调，等价于最早入库那条）；
	// 回传的 src_log_id 取 l.src_log_id 即**上游**日志 ID，与 /logs 接口同源——
	// 前端凭它在日志明细里找回完整行打开详情弹窗，用本地主键会永远查不到。
	rows, err := s.db.QueryContext(ctx,
		`SELECT l.request_id, l.upstream_request_id, l.station_id, l.src_log_id,
		        l.username, l.token_name, l.ip, l.model_name, l.channel_name,
		        l.status_code, l.content, g.attempts, g.first_seen, g.last_seen
		   FROM error_log l
		   JOIN (SELECT request_id, MIN(id) AS first_id, COUNT(*) AS attempts,
		                MIN(created_at) AS first_seen, MAX(created_at) AS last_seen
		           FROM error_log WHERE event_id=?`+filter+`
		          GROUP BY request_id) g ON g.first_id = l.id
		  ORDER BY g.first_seen DESC
		  LIMIT ? OFFSET ?`,
		append(append([]any{eventID}, fargs...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]EventCall, 0, 16)
	for rows.Next() {
		var c EventCall
		if err := rows.Scan(&c.RequestID, &c.UpstreamRequestID, &c.StationID, &c.SrcLogID,
			&c.Username, &c.TokenName, &c.IP, &c.ModelName, &c.ChannelName,
			&c.StatusCode, &c.Content, &c.Attempts, &c.FirstSeen, &c.LastSeen); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// EventChannelStat 是事件内单个渠道的报错事实，供 Tab④ 渠道视角。
// 一期只有业务站侧路由渠道（上游实际渠道需跨站追溯，未落库），
// 分组的优先级/权重需要配置快照表，一期不提供。
type EventChannelStat struct {
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ModelName   string `json:"model_name"`
	StatusCode  int    `json:"status_code"`
	LogCount    int64  `json:"log_count"`
	CallCount   int64  `json:"call_count"`
	UserCount   int64  `json:"user_count"`
	FirstSeen   int64  `json:"first_seen"`
	LastSeen    int64  `json:"last_seen"`
}

// ListEventChannels 按渠道聚合事件内的报错事实，报错条数多的排前。
func (s *Store) ListEventChannels(ctx context.Context, eventID int64) ([]EventChannelStat, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT channel_id, channel_name, model_name, status_code,
		        COUNT(*),
		        COUNT(DISTINCT CASE WHEN request_id <> '' THEN request_id END),
		        COUNT(DISTINCT CASE WHEN username <> '' THEN username END),
		        MIN(created_at), MAX(created_at)
		   FROM error_log WHERE event_id=?
		  GROUP BY channel_id, channel_name, model_name, status_code
		  ORDER BY COUNT(*) DESC`, eventID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]EventChannelStat, 0, 4)
	for rows.Next() {
		var c EventChannelStat
		if err := rows.Scan(&c.ChannelID, &c.ChannelName, &c.ModelName, &c.StatusCode,
			&c.LogCount, &c.CallCount, &c.UserCount, &c.FirstSeen, &c.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListEventUsers 按用户聚合事件影响面，报错条数多的排前。
func (s *Store) ListEventUsers(ctx context.Context, eventID int64) ([]EventUserStat, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT username,
		        GROUP_CONCAT(DISTINCT token_name),
		        COUNT(*),
		        COUNT(DISTINCT CASE WHEN request_id <> '' THEN request_id END),
		        MIN(created_at), MAX(created_at)
		   FROM error_log WHERE event_id=?
		  GROUP BY username ORDER BY COUNT(*) DESC, username ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]EventUserStat, 0, 8)
	for rows.Next() {
		var (
			st     EventUserStat
			tokens sql.NullString
		)
		if err := rows.Scan(&st.Username, &tokens, &st.LogCount, &st.CallCount,
			&st.FirstSeen, &st.LastSeen); err != nil {
			return nil, err
		}
		st.TokenNames = tokens.String
		out = append(out, st)
	}
	return out, rows.Err()
}

// escapeLike 转义 LIKE 模式里的通配符，让用户输入按字面匹配。
// 不转义时输入 % 会匹配任意串、_ 会匹配任意单字符，搜出一堆无关行。
// 反斜杠本身先转义，否则它会把紧随的字符当成转义序列。
// 需配合 SQL 里的 ESCAPE '\' 使用。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	return strings.ReplaceAll(s, "_", `\_`)
}
