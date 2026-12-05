package userbalance

import (
	"net/http"
	"time"
)

// watchStationSummary describes only enabled watches and the last persisted poll.
// It deliberately does not claim to represent all users or tokens on the upstream station.
type watchStationSummary struct {
	StationID       string `json:"station_id"`
	StationName     string `json:"station_name"`
	WatchedUsers    int    `json:"watched_users"`
	WatchedTokens   int    `json:"watched_tokens"`
	BelowCount      int    `json:"below_count"`
	ExpiryCount     int    `json:"expiry_count"`
	UncheckedCount  int    `json:"unchecked_count"`
	StaleCount      int    `json:"stale_count"`
	LatestCheckedAt int64  `json:"latest_checked_at"`
}

// WatchSummary GET /api/watch-summary?station=
// Reads only the userbalance namespace's saved poll results; never calls upstream.
// Missing or stale checks remain explicit rather than being reported as healthy.
func (h *Handler) WatchSummary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	stationID := r.URL.Query().Get("station")
	targets := h.targetStations(stationID)
	if stationID != "" && len(targets) == 0 {
		writeErr(w, http.StatusBadRequest, "站点不存在")
		return
	}
	watches, err := h.store.ListWatches(ctx, stationID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取监控名单失败")
		return
	}
	checks, err := h.store.ListChecks(ctx, stationID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取巡检快照失败")
		return
	}
	alerts, err := h.store.ListAlertStates(ctx, stationID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取告警状态失败")
		return
	}
	out := make([]watchStationSummary, len(targets))
	index := make(map[string]int, len(targets))
	for i, st := range targets {
		index[st.ID] = i
		out[i] = watchStationSummary{StationID: st.ID, StationName: st.Name}
	}
	now := time.Now().Unix()
	staleAfter := int64(pollIntervalFromEnv().Seconds()) * 2
	for _, watch := range watches {
		i, ok := index[watch.StationID]
		if !ok || !watch.Enabled {
			continue
		}
		row := &out[i]
		if watch.Kind == KindUser {
			row.WatchedUsers++
		} else if watch.Kind == KindToken {
			row.WatchedTokens++
		} else {
			continue
		}
		key := stateKey{watch.StationID, watch.Kind, watch.ObjectID}
		check, checked := checks[key]
		if !checked || check.CheckedAt <= 0 || check.CheckedAt < watch.CreatedAt {
			row.UncheckedCount++
			continue
		}
		if check.CheckedAt > row.LatestCheckedAt {
			row.LatestCheckedAt = check.CheckedAt
		}
		if now-check.CheckedAt > staleAfter {
			row.StaleCount++
		}
		if check.State == stateBelow {
			row.BelowCount++
		}
		if watch.Kind == KindToken {
			if state, ok := alerts[alertKey{key, AlertTypeExpiry}]; ok &&
				(state.Detail == expirySoon || state.Detail == expiryExpired) {
				row.ExpiryCount++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stations": out, "scope": "enabled_watches", "stale_after_seconds": staleAfter,
	})
}
