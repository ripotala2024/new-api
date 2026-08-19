package errmon

// 事件详情的聚合查询：受影响用户、独立调用、渠道事实。
// 供详情页四视角 Tab 消费；与 store.go 分离以控制单文件规模。

import (
	"context"
	"database/sql"
	"errors"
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
	SrcLogID          int64  `json:"src_log_id"` // 该次调用的首条日志，供链路查询定位
	Username          string `json:"username"`
	TokenName         string `json:"token_name"`
	IP                string `json:"ip"`
	ModelName         string `json:"model_name"`
	ChannelName       string `json:"channel_name"`
	StatusCode        int    `json:"status_code"`
	Content           string `json:"content"`
	Attempts          int64  `json:"attempts"` // 该 request_id 下的报错日志条数（同站重试）
	FirstSeen         int64  `json:"first_seen"`
	LastSeen          int64  `json:"last_seen"`
}

// callScope 限定 ListEventCalls 的取值范围。
type callScope int

const (
	// scopeSameUser 取与触发用户相同的调用（Tab②）。
	scopeSameUser callScope = iota
	// scopeOtherUser 取触发用户之外的调用（Tab③ 展开）。
	scopeOtherUser
)

// TriggerUser 返回事件的触发用户（首条日志的用户），用于划分 Tab②/③ 的边界。
func (s *Store) TriggerUser(ctx context.Context, eventID int64) (string, error) {
	var u string
	err := s.db.QueryRowContext(ctx,
		`SELECT username FROM error_log WHERE event_id=?
		  ORDER BY created_at ASC, id ASC LIMIT 1`, eventID).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return u, err
}

// ListEventCalls 按 request_id 聚合事件内的独立调用。
// 同一 request_id 下的多条日志是同站重试，合并为一行并记 attempts，不重复计调用。
// 空 request_id 的日志无法归成调用（上游未记录），单独成行以免丢失证据。
func (s *Store) ListEventCalls(ctx context.Context, eventID int64, scope callScope, triggerUser string) ([]EventCall, error) {
	cmp := "="
	if scope == scopeOtherUser {
		cmp = "<>"
	}
	// MIN(id) 取该次调用的首条日志，用于链路查询定位；其余字段取同一条以保持一致。
	rows, err := s.db.QueryContext(ctx,
		`SELECT l.request_id, l.upstream_request_id, l.station_id, l.id,
		        l.username, l.token_name, l.ip, l.model_name, l.channel_name,
		        l.status_code, l.content, g.attempts, g.first_seen, g.last_seen
		   FROM error_log l
		   JOIN (SELECT request_id, MIN(id) AS first_id, COUNT(*) AS attempts,
		                MIN(created_at) AS first_seen, MAX(created_at) AS last_seen
		           FROM error_log WHERE event_id=? AND username `+cmp+` ?
		          GROUP BY request_id) g ON g.first_id = l.id
		  ORDER BY g.first_seen DESC`, eventID, triggerUser)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]EventCall, 0, 16)
	for rows.Next() {
		var c EventCall
		if err := rows.Scan(&c.RequestID, &c.UpstreamRequestID, &c.StationID, &c.SrcLogID,
			&c.Username, &c.TokenName, &c.IP, &c.ModelName, &c.ChannelName,
			&c.StatusCode, &c.Content, &c.Attempts, &c.FirstSeen, &c.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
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
