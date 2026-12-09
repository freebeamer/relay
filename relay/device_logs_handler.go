package relay

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxDeviceLogBytes caps one uploaded log body. The phone keeps at most
// a 2 MiB log file, so this leaves headroom for JSON escaping.
const maxDeviceLogBytes = 6 << 20

// maxDeviceLogText caps the log text itself, after decoding.
const maxDeviceLogText = 4 << 20

var uploadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// DeviceLogUpload is the body of POST /v1/logs.
type DeviceLogUpload struct {
	UploadID   string    `json:"upload_id"`
	Reason     string    `json:"reason"`
	AppVersion string    `json:"app_version"`
	CreatedAt  time.Time `json:"created_at"`
	Text       string    `json:"text"`
}

// deviceLogUploadHandler handles POST /v1/logs (device session): a
// paired phone publishes a connection log for review. The log is
// attributed to the authenticated client, never to anything in the
// body. Repeats of an upload_id are accepted and stored once.
func deviceLogUploadHandler(store Store) http.HandlerFunc {
	return requireDeviceSession(store, func(w http.ResponseWriter, r *http.Request) {
		client, _ := clientFromContext(r.Context())
		r.Body = http.MaxBytesReader(w, r.Body, maxDeviceLogBytes)
		var req DeviceLogUpload
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "malformed log upload: "+err.Error())
			return
		}
		switch {
		case !uploadIDPattern.MatchString(req.UploadID):
			writeError(w, http.StatusBadRequest, "upload_id must be 8-64 characters of A-Z, a-z, 0-9, _ or -")
			return
		case req.Text == "" || len(req.Text) > maxDeviceLogText || !utf8.ValidString(req.Text):
			writeError(w, http.StatusBadRequest, "text must be non-empty UTF-8 of at most 4 MiB")
			return
		case len(req.Reason) > 200 || len(req.AppVersion) > 64:
			writeError(w, http.StatusBadRequest, "reason or app_version too long")
			return
		}
		now := time.Now().UTC()
		created := req.CreatedAt
		if created.IsZero() {
			created = now
		}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "unspecified"
		}
		_, err := store.SaveDeviceLog(r.Context(), DeviceLog{
			ClientID:   client.ID,
			UploadID:   req.UploadID,
			Reason:     reason,
			AppVersion: req.AppVersion,
			CreatedAt:  created,
			ReceivedAt: now,
			Body:       req.Text,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to store log")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}

// deviceLogListHandler handles GET /v1/logs (admin): newest first,
// without bodies. Query: client (optional), limit (default 50, max 500).
func deviceLogListHandler(store Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeError(w, http.StatusBadRequest, "limit must be 1-500")
				return
			}
			limit = n
		}
		logs, err := store.ListDeviceLogs(r.Context(), r.URL.Query().Get("client"), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to list logs")
			return
		}
		writeJSON(w, http.StatusOK, logs)
	}
}

// deviceLogGetHandler handles GET /v1/logs/{client}/{upload} (admin):
// the log text as text/plain.
func deviceLogGetHandler(store Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		entry, err := store.GetDeviceLog(r.Context(), r.PathValue("client"), r.PathValue("upload"))
		if errors.Is(err, ErrDeviceLogNotFound) {
			writeError(w, http.StatusNotFound, "log not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to read log")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write([]byte(entry.Body))
	}
}
