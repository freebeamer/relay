package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func uploadLog(t *testing.T, serverURL, bearer string, body DeviceLogUpload) int {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, serverURL+"/v1/logs", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func adminGet(t *testing.T, url, token string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func TestDeviceLogPublishAndReview(t *testing.T) {
	server, _ := newTestServer(t)
	clientID, priv := pairFreshDevice(t, server.URL, "Kris phone")
	session := authenticateViaHTTP(t, server.URL, clientID, priv)

	upload := DeviceLogUpload{
		UploadID:   "log_0001abcd",
		Reason:     "session ended: FAILED monitor",
		AppVersion: "1.0.0+1",
		CreatedAt:  time.Now().UTC(),
		Text:       "2026-11-27T18:55:07 [rx] hsfz diagnostic: 12 f4 7f 2c 12\n",
	}
	if code := uploadLog(t, server.URL, "", upload); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload: status = %d, want 401", code)
	}
	if code := uploadLog(t, server.URL, session, upload); code != http.StatusAccepted {
		t.Fatalf("upload: status = %d", code)
	}
	// A retry of the same upload is accepted and stored once.
	if code := uploadLog(t, server.URL, session, upload); code != http.StatusAccepted {
		t.Fatalf("retry: status = %d", code)
	}
	bad := upload
	bad.UploadID = "x"
	if code := uploadLog(t, server.URL, session, bad); code != http.StatusBadRequest {
		t.Fatalf("bad upload_id: status = %d, want 400", code)
	}

	// A device session can't read logs back; only the admin can.
	if code, _ := adminGet(t, server.URL+"/v1/logs", session); code != http.StatusUnauthorized {
		t.Fatalf("list with device token: status = %d, want 401", code)
	}
	code, body := adminGet(t, server.URL+"/v1/logs", testAdminToken)
	if code != http.StatusOK {
		t.Fatalf("list: status = %d", code)
	}
	var logs []DeviceLog
	if err := json.Unmarshal(body, &logs); err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].ClientID != clientID || logs[0].ClientName != "Kris phone" ||
		logs[0].Reason != upload.Reason || logs[0].Size != len(upload.Text) || logs[0].Body != "" {
		t.Fatalf("list = %+v", logs)
	}

	code, body = adminGet(t, server.URL+"/v1/logs/"+clientID+"/"+upload.UploadID, testAdminToken)
	if code != http.StatusOK || string(body) != upload.Text {
		t.Fatalf("get: status = %d, body = %q", code, body)
	}
	if code, _ := adminGet(t, server.URL+"/v1/logs/"+clientID+"/nope_nope", testAdminToken); code != http.StatusNotFound {
		t.Fatalf("missing log: status = %d, want 404", code)
	}
}

func TestDeviceLogPruneAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "relay.sqlite")
	store, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if _, err := store.SaveDeviceLog(ctx, DeviceLog{ClientID: "c", UploadID: "old_old_1", Reason: "r", CreatedAt: old, ReceivedAt: old, Body: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveDeviceLog(ctx, DeviceLog{ClientID: "c", UploadID: "new_new_1", Reason: "r", CreatedAt: time.Now(), ReceivedAt: time.Now(), Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if n, err := store.PruneDeviceLogsOlderThan(ctx, time.Now().Add(-24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("prune = %d, %v; want 1", n, err)
	}
	store.Close()

	// Reopening an already-migrated database must not fail or lose data.
	store, err = NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	logs, err := store.ListDeviceLogs(ctx, "", 10)
	if err != nil || len(logs) != 1 || logs[0].UploadID != "new_new_1" {
		t.Fatalf("after reopen: %+v, %v", logs, err)
	}
}
