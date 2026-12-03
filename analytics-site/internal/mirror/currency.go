package mirror

import (
	"net/http"
	"path/filepath"
)

type displayCurrency struct {
	Rate float64 `json:"usd_to_cny"`
}

func validRate(rate float64) bool { return rate > 0 && rate <= 1000 }

func (s *Server) currency() Currency {
	s.currencyMu.RLock()
	defer s.currencyMu.RUnlock()
	c := s.opt.Currency
	c.Rate = s.rate
	return c
}

func (s *Server) setCurrency(w http.ResponseWriter, r *http.Request) {
	var cfg displayCurrency
	if decode(w, r, &cfg) != nil || !validRate(cfg.Rate) {
		fail(w, 400, "INVALID_CURRENCY_RATE")
		return
	}
 if s.opt.Runtime!=nil{s.saveLegacyCurrency(w,r,cfg.Rate);return}
	s.currencyMu.Lock()
	if err := durableJSON(filepath.Join(s.store.Root, "currency.json"), cfg); err != nil {
		s.currencyMu.Unlock()
		fail(w, 500, "SETTINGS_PERSIST_FAILED")
		return
	}
	s.rate = cfg.Rate
	s.currencyMu.Unlock()
	writeJSON(w, 200, s.currency())
}
