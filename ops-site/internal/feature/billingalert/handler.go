package billingalert

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func respond(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func problem(w http.ResponseWriter, status int, msg string) {
	respond(w, status, map[string]string{"error": msg})
}

func (f featureRuntime) stations(w http.ResponseWriter, _ *http.Request) {
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	result := []item{}
	if f.deps.Stations != nil {
		for _, st := range f.deps.Stations.BusinessStations() {
			result = append(result, item{st.ID, st.Name})
		}
	}
	respond(w, 200, result)
}

const pageSize = 50

func (f featureRuntime) records(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	station := q.Get("station")
	if f.deps.Stations == nil {
		problem(w, 400, "请选择业务站")
		return
	}
	if st, ok := f.deps.Stations.Get(station); !ok || st.IsMain {
		problem(w, 400, "请选择业务站")
		return
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			problem(w, 400, "分页参数无效")
			return
		}
		before = n
	}
	since := int64(0)
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			problem(w, 400, "起始时间无效")
			return
		}
		since = n
	}
	if q.Get("tab") == "history" {
		if before == 0 {
			before = 1<<63 - 1
		}
		f.history(w, r, station, before, since)
		return
	}
	groupBy, sortBy := "0", "created_at"
	switch q.Get("sort") {
	case "", "time":
	case "amount":
		// A legacy snapshot without a conversion rate follows dollar amounts and sorts in quota.
		groupBy = `CASE WHEN json_extract(snapshot, '$.quota_per_unit') > 0 THEN 0 ELSE 1 END`
		sortBy = `CASE WHEN json_extract(snapshot, '$.quota_per_unit') > 0
			THEN json_extract(snapshot, '$.quota') * 1.0 / json_extract(snapshot, '$.quota_per_unit')
			ELSE json_extract(snapshot, '$.quota') END`
	default:
		problem(w, 400, "排序字段无效")
		return
	}
	switch q.Get("order") {
	case "asc":
	case "", "desc":
		sortBy = "-(" + sortBy + ")"
	default:
		problem(w, 400, "排序方向无效")
		return
	}
	// Keep closed records available as cursor anchors if another operator closes a row between pages.
	rows, err := f.db.QueryContext(r.Context(), `WITH ordered AS NOT MATERIALIZED (
		SELECT id,snapshot,state,created_at,`+groupBy+` AS sort_group,`+sortBy+` AS sort_value
		FROM billing_alert WHERE station=?
	) SELECT id,snapshot,state FROM ordered
	WHERE state NOT IN ('done','dismissed') AND `+nonzeroCharge+` AND created_at>=?
	AND (?=0 OR (sort_group,sort_value,-id) > (SELECT sort_group,sort_value,-id FROM ordered WHERE id=?))
	ORDER BY sort_group,sort_value,-id LIMIT ?`, station, since, before, before, pageSize+1)
	if err != nil {
		problem(w, 500, "读取待处理记录失败")
		return
	}
	items, err := scanAlerts(rows)
	if err != nil {
		problem(w, 500, "读取待处理记录失败")
		return
	}
	var next int64
	if len(items) > pageSize {
		items = items[:pageSize]
		next = items[pageSize-1].ID
	}
	respond(w, 200, map[string]any{"items": items, "next": next})
}

type historyItem struct {
	ID       int64           `json:"id"`
	Actor    string          `json:"actor"`
	Method   string          `json:"method"`
	Started  int64           `json:"started_at"`
	Finished *int64          `json:"finished_at"`
	Outcome  string          `json:"outcome"`
	Alert    json.RawMessage `json:"alert"`
	Request  json.RawMessage `json:"request"`
	Result   json.RawMessage `json:"result"`
}

func (f featureRuntime) history(w http.ResponseWriter, r *http.Request, station string, before, since int64) {
	rows, err := f.db.QueryContext(r.Context(), `SELECT h.id,h.actor,h.method,h.started_at,h.finished_at,h.outcome,a.snapshot,h.request,h.result FROM billing_action h JOIN billing_alert a ON a.id=h.alert_id WHERE a.station=? AND h.id<? AND h.started_at>=? ORDER BY h.id DESC LIMIT ?`, station, before, since, pageSize+1)
	if err != nil {
		problem(w, 500, "读取处理历史失败")
		return
	}
	defer rows.Close()
	items := []historyItem{}
	for rows.Next() {
		var h historyItem
		var alertRaw, requestRaw, resultRaw string
		if err := rows.Scan(&h.ID, &h.Actor, &h.Method, &h.Started, &h.Finished, &h.Outcome, &alertRaw, &requestRaw, &resultRaw); err != nil {
			problem(w, 500, "读取处理历史失败")
			return
		}
		h.Alert, h.Request, h.Result = json.RawMessage(alertRaw), json.RawMessage(requestRaw), json.RawMessage(resultRaw)
		items = append(items, h)
	}
	if rows.Err() != nil {
		problem(w, 500, "读取处理历史失败")
		return
	}
	var next int64
	if len(items) > pageSize {
		items = items[:pageSize]
		next = items[pageSize-1].ID
	}
	respond(w, 200, map[string]any{"items": items, "next": next})
}

var amountPattern = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,6})?$`)

func (f featureRuntime) getNotificationConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := f.loadNotificationConfig(r.Context())
	if err != nil {
		problem(w, http.StatusInternalServerError, "读取钉钉通知门槛失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, cfg)
}

func (f featureRuntime) updateNotificationConfig(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "仅接收 JSON")
		return
	}
	var cfg notificationConfig
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&cfg) != nil || !amountPattern.MatchString(cfg.MinAmountUSD) {
		problem(w, http.StatusBadRequest, "请输入非负美元金额，最多 6 位小数")
		return
	}
	if err := f.saveNotificationConfig(r.Context(), cfg); err != nil {
		problem(w, http.StatusInternalServerError, "保存钉钉通知门槛失败")
		return
	}
	respond(w, http.StatusOK, cfg)
}

type resolution struct {
	Method string `json:"method"`
	upstream.BillingAdjustment
}

func (f featureRuntime) resolve(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		problem(w, 415, "仅接收 JSON")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		problem(w, 400, "记录 ID 无效")
		return
	}
	var body resolution
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil || !body.valid() {
		problem(w, 400, "请填写有效的最终美元金额和非负整数 token")
		return
	}
	station := r.URL.Query().Get("station")
	if f.deps.Stations == nil {
		problem(w, 400, "请选择可用的业务站")
		return
	}
	if st, ok := f.deps.Stations.Get(station); !ok || st.IsMain {
		problem(w, 400, "请选择可用的业务站")
		return
	}
	if f.deps.Actor == nil {
		problem(w, 403, "无法识别操作人")
		return
	}
	actor := f.deps.Actor(r)
	if actor == "" {
		problem(w, 403, "无法识别操作人")
		return
	}
	ctx := r.Context()
	var state string
	err = f.db.QueryRowContext(ctx, `SELECT request_id,state FROM billing_alert WHERE id=? AND station=? AND `+nonzeroCharge, id, station).Scan(&body.RequestID, &state)
	if errors.Is(err, sql.ErrNoRows) {
		problem(w, 404, "站点未找到该异常记录")
		return
	}
	if err != nil {
		problem(w, 500, "读取异常记录失败")
		return
	}
	if state == "done" || state == "dismissed" {
		problem(w, 409, "该记录已处理，请查看历史")
		return
	}
	if body.Method == "dismiss" {
		err := f.dismiss(ctx, id, actor, body)
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, 409, "记录正在处理、已关闭或仍需更新日志，请刷新")
			return
		}
		if err != nil {
			problem(w, 500, "无法保存核查结果，请重试")
			return
		}
		respond(w, 200, map[string]string{"outcome": "dismissed"})
		return
	}
	api, err := f.api(station)
	if err != nil {
		problem(w, 400, "请选择可用的业务站")
		return
	}
	token, err := f.beginAction(ctx, id, actor, body)
	if errors.Is(err, sql.ErrNoRows) {
		problem(w, 409, "该记录正在处理或已处理，请刷新")
		return
	}
	if err != nil {
		problem(w, 500, "无法记录操作，本次未提交")
		return
	}
	f.applyResolution(w, r, api, id, token, body)
}

func (b resolution) valid() bool {
	if b.Method == "upstream" || b.Method == "dismiss" {
		return true
	}
	return b.Method == "manual" && amountPattern.MatchString(b.Amount) &&
		b.Input != nil && *b.Input >= 0 && b.Cache != nil && *b.Cache >= 0 &&
		(b.CacheCreation == nil || *b.CacheCreation >= 0) && (b.Output == nil || *b.Output >= 0)
}

func (f featureRuntime) dismiss(ctx context.Context, id int64, actor string, body resolution) error {
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	result, err := tx.ExecContext(ctx, `UPDATE billing_alert SET state='dismissed' WHERE id=? AND state='pending' AND `+nonzeroCharge+` AND NOT EXISTS
		(SELECT 1 FROM billing_action WHERE alert_id=? AND outcome='processing' AND started_at>?)`, id, id, now-120)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	raw, err := json.Marshal(map[string]string{"method": "dismiss", "request_id": body.RequestID})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO billing_action(alert_id,actor,method,started_at,finished_at,request,outcome)
		VALUES(?,?,'dismiss',?,?,?,'dismissed')`, id, actor, now, now, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

func (f featureRuntime) beginAction(ctx context.Context, id int64, actor string, body resolution) (int64, error) {
	now := time.Now().Unix()
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	// 业务站客户端至多等待 60 秒；过期的本地操作允许重试，由业务站凭证保证不重复动账。
	result, err := f.db.ExecContext(ctx, `INSERT INTO billing_action(alert_id,actor,method,started_at,request)
 SELECT id,?,?,?,? FROM billing_alert WHERE id=? AND state NOT IN ('done','dismissed') AND `+nonzeroCharge+` AND NOT EXISTS
 (SELECT 1 FROM billing_action WHERE alert_id=? AND outcome='processing' AND started_at>?)`, actor, body.Method, now, string(raw), id, id, now-120)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, sql.ErrNoRows
	}
	return result.LastInsertId()
}

func (f featureRuntime) applyResolution(w http.ResponseWriter, r *http.Request, api upstream.BillingAlertAPI, id, actionID int64, body resolution) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 65*time.Second)
	defer cancel()
	var receipt upstream.BillingResult
	var err error
	if body.Method == "upstream" {
		receipt, err = api.ReconcileBilling(ctx, body.RequestID)
	} else {
		receipt, err = api.AdjustBilling(ctx, body.BillingAdjustment)
	}
	outcome := "done"
	data := map[string]any{"response": receipt}
	if err != nil || !receipt.FinancialApplied || receipt.Receipt.RequestID != body.RequestID || receipt.Receipt.ID <= 0 {
		outcome = "failed"
		data = map[string]any{"message": "业务站未确认调账结果，请先核对业务站凭证"}
		if e, ok := err.(*upstream.UpstreamError); ok {
			data["code"] = e.Code
			var detail struct {
				Reason string `json:"reason"`
			}
			if body.Method == "upstream" && e.Code == "upstream_error" && json.Unmarshal([]byte(e.Msg), &detail) == nil {
				switch detail.Reason {
				case "upstream_stream_abnormal":
					data["message"] = "上游日志记录了流异常，未调账。请先人工核对用量。"
				case "transport_error", "deadline_exceeded":
					data["message"] = "业务站未能连接上游用量接口或请求超时，未调账。"
				case "http_429", "http_502", "http_503", "http_504":
					data["message"] = "上游用量接口暂不可用，请稍后重试。未调账。"
				case "http_404", "usage_not_available", "no_usable_usage":
					data["message"] = "上游没有返回这条请求的可用用量，未调账。"
				case "http_401", "http_403":
					data["message"] = "上游拒绝了用量查询，请核对渠道鉴权。未调账。"
				case "missing_lookup_parameters", "invalid_lookup_url", "invalid_channel_proxy":
					data["message"] = "回查参数或渠道配置不完整，未调账。"
				}
			}
		}
	}
	if outcome == "done" && !receipt.Receipt.LogUpdated {
		outcome = "log_pending"
	}
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancelPersist()
	if err := f.finishAction(persist, id, actionID, outcome, data); err != nil {
		problem(w, 500, "本地记录保存失败，请先查验业务站凭证")
		return
	}
	if outcome == "failed" {
		problem(w, 502, data["message"].(string))
		return
	}
	respond(w, 200, map[string]any{"outcome": outcome, "result": receipt})
}

func (f featureRuntime) finishAction(ctx context.Context, id, actionID int64, outcome string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE billing_action SET outcome=?,result=?,finished_at=? WHERE id=?`, outcome, string(raw), time.Now().Unix(), actionID); err != nil {
		return err
	}
	if outcome != "failed" {
		if _, err := tx.ExecContext(ctx, `UPDATE billing_alert SET state=? WHERE id=? AND state NOT IN ('done','dismissed')`, outcome, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
