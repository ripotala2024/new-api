// Package station 维护主站注册表，按 id 取 {base_url, sk, uid}。
package station

// Station 是单个主站条目（SK 已解出真值）。
type Station struct {
	ID, Name, BaseURL, SK string
	UID                   int
}

// Registry 保存有序 station 列表与默认站 id。
type Registry struct {
	stations  []Station
	byID      map[string]Station
	defaultID string
}

// New 用有序 station 列表与默认站 id 构建注册表。
func New(stations []Station, defaultID string) *Registry {
	byID := make(map[string]Station, len(stations))
	for _, s := range stations {
		byID[s.ID] = s
	}
	if defaultID == "" && len(stations) > 0 {
		defaultID = stations[0].ID
	}
	return &Registry{stations: stations, byID: byID, defaultID: defaultID}
}

// Get 按 id 取 station，第二返回值表示是否存在。
func (r *Registry) Get(id string) (Station, bool) {
	s, ok := r.byID[id]
	return s, ok
}

// Default 返回默认 station（缺省取列表首个）。
func (r *Registry) Default() Station {
	if s, ok := r.byID[r.defaultID]; ok {
		return s
	}
	if len(r.stations) > 0 {
		return r.stations[0]
	}
	return Station{}
}

// All 返回有序 station 列表副本。
func (r *Registry) All() []Station {
	out := make([]Station, len(r.stations))
	copy(out, r.stations)
	return out
}
