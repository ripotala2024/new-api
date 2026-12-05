package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Read-only view of New API's existing quota_data endpoint. It intentionally
// never uses the mirror Store, DuckDB, sync watermarks, or a browser-supplied URL.
const (
	trafficHours = 48
	trafficTopModels = 12
	trafficMaxBody = 2 << 20
	trafficMaxRows = 20000
	trafficMaxCount int64 = 9007199254740991 // safe integer in the browser
	trafficTTL = 5 * time.Minute
	trafficRetry = time.Minute
)

type trafficConfig struct {
	enabled bool
	origin string
	userID int64
	token string
}

func readTrafficConfig(get func(string) string, mode string) (trafficConfig, error) {
	var cfg trafficConfig
	switch get("ANALYTICS_TRAFFIC_ENABLED") {
	case "", "0":
		return cfg, nil
	case "1":
		cfg.enabled = true
	default:
		return cfg, errors.New("invalid ANALYTICS_TRAFFIC_ENABLED")
	}
	if mode != "mirror" {
		return cfg, errors.New("traffic integration requires mirror mode")
	}
	u, err := url.Parse(get("ANALYTICS_TRAFFIC_ORIGIN"))
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(u.Scheme == "http" && get("ANALYTICS_TRAFFIC_ALLOW_HTTP") == "1")) {
		return cfg, errors.New("invalid ANALYTICS_TRAFFIC_ORIGIN: use a trusted HTTPS origin (HTTP requires explicit deployment opt-in)")
	}
	cfg.origin = strings.TrimSuffix(u.String(), "/")
	cfg.userID, err = strconv.ParseInt(get("ANALYTICS_TRAFFIC_USER_ID"), 10, 64)
	if err != nil || cfg.userID <= 0 {
		return cfg, errors.New("invalid ANALYTICS_TRAFFIC_USER_ID")
	}
	cfg.token = get("ANALYTICS_TRAFFIC_ACCESS_TOKEN")
	if cfg.token == "" || len(cfg.token) > 8192 || strings.ContainsAny(cfg.token, " \t\r\n\x00") {
		return cfg, errors.New("invalid ANALYTICS_TRAFFIC_ACCESS_TOKEN: use the raw system access token")
	}
	return cfg, nil
}

type trafficRow struct {
	Model string `json:"model_name"`
	Timestamp *int64 `json:"created_at"`
	Count *int64 `json:"count"`
}

type trafficModel struct {
	Name string `json:"name"`
	Other bool `json:"other,omitempty"`
	Counts []int64 `json:"counts"`
}

type trafficBucket struct {
	Timestamp int64 `json:"timestamp"`
	Total int64 `json:"total"`
	Reported bool `json:"reported"`
	Partial bool `json:"partial"`
}

type trafficSnapshot struct {
	FetchedAt int64 `json:"fetched_at"`
	Buckets []trafficBucket `json:"buckets"`
	Models []trafficModel `json:"models"`
}

type trafficResponse struct {
	Status string `json:"status"`
	Error string `json:"error,omitempty"`
	Data *trafficSnapshot `json:"data,omitempty"`
}

var (
	errTrafficUnavailable = errors.New("TRAFFIC_UPSTREAM_UNAVAILABLE")
	errTrafficAuth = errors.New("TRAFFIC_UPSTREAM_AUTH_FAILED")
	errTrafficInvalid = errors.New("TRAFFIC_UPSTREAM_RESPONSE_INVALID")
)

// One cached 48-hour result per process. All users and time-range choices
// share it; only the first eligible request performs an upstream call.
// Failed attempts never overwrite the last successful snapshot.
type trafficService struct {
	cfg trafficConfig
	client *http.Client
	mu sync.Mutex
	last *trafficSnapshot
	lastAttempt time.Time
	lastError string
	inFlight bool
}

func newTrafficService(cfg trafficConfig) *trafficService {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // do not implicitly forward an administrator credential to a proxy
	transport.MaxIdleConns = 2
	transport.MaxIdleConnsPerHost = 1
	transport.MaxConnsPerHost = 1
	transport.MaxResponseHeaderBytes = 64 << 10
	return &trafficService{cfg: cfg, client: &http.Client{
		Transport: transport,
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (s *trafficService) read(ctx context.Context, now time.Time) trafficResponse {
	if s == nil || !s.cfg.enabled {
		return trafficResponse{Status: "disabled"}
	}
	s.mu.Lock()
	if s.inFlight {
		out := trafficResponse{Status: "refreshing", Data: s.last, Error: s.lastError}
		s.mu.Unlock()
		return out
	}
	ttl := trafficTTL
	if s.lastError != "" { ttl = trafficRetry }
	if !s.lastAttempt.IsZero() && now.Sub(s.lastAttempt) < ttl {
		out := s.responseLocked()
		s.mu.Unlock()
		return out
	}
	s.inFlight = true
	s.lastAttempt = now
	s.mu.Unlock()

	result, err := s.fetch(ctx, now)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight = false
	if err != nil {
		s.lastError = err.Error() // only fixed, redacted error codes
	} else {
		s.last = result
		s.lastError = ""
	}
	return s.responseLocked()
}

func (s *trafficService) responseLocked() trafficResponse {
	status := "ok"
	if s.lastError != "" {
		status = "unavailable"
		if s.last != nil { status = "stale" }
	}
	return trafficResponse{Status: status, Data: s.last, Error: s.lastError}
}

func (s *trafficService) fetch(ctx context.Context, now time.Time) (*trafficSnapshot, error) {
	hour := now.Unix() / 3600 * 3600
	start := hour - (trafficHours-1)*3600
	q := url.Values{
		"start_timestamp": {strconv.FormatInt(start, 10)},
		"end_timestamp": {strconv.FormatInt(now.Unix(), 10)},
		"default_time": {"hour"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.origin+"/api/data/?"+q.Encode(), nil)
	if err != nil { return nil, errTrafficUnavailable }
	req.Header.Set("Authorization", "Bearer "+s.cfg.token)
	req.Header.Set("New-Api-User", strconv.FormatInt(s.cfg.userID, 10))
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil { return nil, errTrafficUnavailable }
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, errTrafficAuth
	}
	if res.StatusCode != http.StatusOK { return nil, errTrafficUnavailable }
	raw, err := io.ReadAll(io.LimitReader(res.Body, trafficMaxBody+1))
	if err != nil || len(raw) > trafficMaxBody { return nil, errTrafficInvalid }
	var envelope struct {
		Success bool `json:"success"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || len(envelope.Data) == 0 {
		return nil, errTrafficInvalid
	}
	if !envelope.Success { return nil, errTrafficUnavailable }
	var rows []trafficRow
	if json.Unmarshal(envelope.Data, &rows) != nil || len(rows) > trafficMaxRows {
		return nil, errTrafficInvalid
	}
	return buildTrafficSnapshot(rows, now.Unix(), start)
}

func buildTrafficSnapshot(rows []trafficRow, now, start int64) (*trafficSnapshot, error) {
	out := &trafficSnapshot{FetchedAt: now, Buckets: make([]trafficBucket, trafficHours), Models: []trafficModel{}}
	for i := range out.Buckets {
		out.Buckets[i] = trafficBucket{Timestamp: start + int64(i)*3600, Partial: i == trafficHours-1}
	}
	totals := make(map[string]int64)
	var grandTotal int64
	for _, row := range rows {
		if row.Timestamp == nil || row.Count == nil || row.Model == "" || len(row.Model) > 1024 ||
			*row.Timestamp < start || *row.Timestamp >= start+trafficHours*3600 || (*row.Timestamp-start)%3600 != 0 ||
			*row.Count < 0 || *row.Count > trafficMaxCount-grandTotal {
			return nil, errTrafficInvalid
		}
		i := int((*row.Timestamp-start)/3600)
		out.Buckets[i].Reported = true
		out.Buckets[i].Total += *row.Count
		grandTotal += *row.Count
		totals[row.Model] += *row.Count
	}
	names := make([]string, 0, len(totals))
	for name := range totals { names = append(names, name) }
	sort.Slice(names, func(i,j int) bool {
		if totals[names[i]] == totals[names[j]] { return names[i] < names[j] }
		return totals[names[i]] > totals[names[j]]
	})
	index := make(map[string]int)
	for i, name := range names {
		if i >= trafficTopModels { break }
		index[name] = i
		out.Models = append(out.Models, trafficModel{Name:name, Counts:make([]int64, trafficHours)})
	}
	otherIndex := -1
	if len(names) > trafficTopModels {
		otherIndex = len(out.Models)
		out.Models = append(out.Models, trafficModel{Name:"其他模型", Other:true, Counts:make([]int64, trafficHours)})
	}
	for _, row := range rows {
		i, ok := index[row.Model]
		if !ok { i = otherIndex }
		out.Models[i].Counts[int((*row.Timestamp-start)/3600)] += *row.Count
	}
	return out, nil
}

func (s *Server) trafficTrend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.traffic.read(r.Context(), time.Now()))
}
