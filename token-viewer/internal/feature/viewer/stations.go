// Package viewer 实现站点列表接口。
package viewer

import (
	"encoding/json"
	"net/http"
)

// handleStations 返回可用站点列表。
func (f *Feature) handleStations(w http.ResponseWriter, r *http.Request) {
	stations := f.stations.MainStations()

	type stationResp struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	resp := struct {
		Stations []stationResp `json:"stations"`
	}{}

	for _, s := range stations {
		resp.Stations = append(resp.Stations, stationResp{
			ID:   s.ID,
			Name: s.Name,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}
