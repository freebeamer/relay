package relay

import (
	"log"
	"net/http"
	"strconv"

	"github.com/freebeamer/core/pkg/relayapi"
	"github.com/freebeamer/core/pkg/telemetry"
)

const maxSessionSamples = 1000

// SessionSamplesResponse is the body of GET /v1/sessions/{session}/samples.
// Samples have the live feed's shape, with Backfill set. When More is
// true, ask again with after_sequence set to the last sample's sequence.
type SessionSamplesResponse struct {
	Samples []relayapi.LiveEnvelope `json:"samples"`
	More    bool                    `json:"more"`
}

// sessionSamplesHandler handles GET /v1/sessions/{session}/samples
// (admin-only): the session's samples still within retention, in
// sequence order. Query: after_sequence (default: from the start) and
// limit (1–1000, default 1000).
func sessionSamplesHandler(store Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := r.PathValue("session")
		if session == "" || len(session) > 128 {
			writeError(w, http.StatusBadRequest, "invalid session ID")
			return
		}
		q := r.URL.Query()
		after := int64(-1)
		if v := q.Get("after_sequence"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 || uint64(n) > telemetry.MaxSequence {
				writeError(w, http.StatusBadRequest, "invalid after_sequence")
				return
			}
			after = n
		}
		limit := maxSessionSamples
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > maxSessionSamples {
				writeError(w, http.StatusBadRequest, "invalid limit")
				return
			}
			limit = n
		}
		samples, err := store.SessionSamples(r.Context(), session, after, limit+1)
		if err != nil {
			log.Printf("relay: session samples: %v", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		resp := SessionSamplesResponse{Samples: []relayapi.LiveEnvelope{}, More: len(samples) > limit}
		if resp.More {
			samples = samples[:limit]
		}
		for _, s := range samples {
			resp.Samples = append(resp.Samples, relayapi.LiveEnvelope{
				Version: s.Version, Session: s.Session, Sequence: s.Sequence, ReceivedAt: s.ReceivedAt,
				DeviceID: s.DeviceID, Timestamp: s.Timestamp, Values: s.Values, Backfill: true,
			})
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
