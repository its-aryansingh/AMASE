package api

import "net/http"

// Harness describes one runnable agent or a known agent unavailable in this build.
type Harness struct {
	ID        string `json:"id"`
	Agent     string `json:"agent,omitempty"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func (s *server) handleHarnesses(w http.ResponseWriter, _ *http.Request) {
	harnesses := []Harness{}
	if s.harnesses != nil {
		harnesses = append(harnesses, s.harnesses()...)
	}
	writeJSON(w, http.StatusOK, struct {
		Harnesses []Harness `json:"harnesses"`
	}{harnesses})
}
