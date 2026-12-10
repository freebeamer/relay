package relay

import (
	"encoding/json"
	"net/http"
	"testing"
)

func getSessionSamples(t *testing.T, url, bearer string) (int, SessionSamplesResponse) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body SessionSamplesResponse
	json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestSessionSamplesReplaysInSequenceOrder(t *testing.T) {
	server, sessionToken := newTestServer(t)
	session := contractSample(t).Session.ID
	// Uploaded out of order, as a phone's spool may deliver them.
	for _, seq := range []uint64{2, 0, 3, 1} {
		sample := contractSample(t)
		sample.Sequence = &seq
		sample.Values["RPM"] = float64(1000 + seq)
		if resp := postTelemetry(t, server.URL, sessionToken, sample); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("upload %d: %d", seq, resp.StatusCode)
		}
	}
	other := contractSample(t)
	other.Session.ID = "another-session"
	postTelemetry(t, server.URL, sessionToken, other)

	base := server.URL + "/v1/sessions/" + session + "/samples"
	if code, _ := getSessionSamples(t, base, ""); code != http.StatusUnauthorized {
		t.Fatalf("no admin token: %d", code)
	}
	code, body := getSessionSamples(t, base+"?limit=3", testAdminToken)
	if code != http.StatusOK || len(body.Samples) != 3 || !body.More {
		t.Fatalf("first page: %d %+v", code, body)
	}
	for i, s := range body.Samples {
		if *s.Sequence != uint64(i) || s.Values["RPM"] != float64(1000+i) || s.Session.ID != session || !s.Backfill || s.ReceivedAt == nil {
			t.Fatalf("sample %d: %+v", i, s)
		}
	}
	code, body = getSessionSamples(t, base+"?after_sequence=2", testAdminToken)
	if code != http.StatusOK || len(body.Samples) != 1 || *body.Samples[0].Sequence != 3 || body.More {
		t.Fatalf("second page: %d %+v", code, body)
	}
	if code, body = getSessionSamples(t, server.URL+"/v1/sessions/unknown/samples", testAdminToken); code != http.StatusOK || len(body.Samples) != 0 {
		t.Fatalf("unknown session: %d %+v", code, body)
	}
	for _, q := range []string{"?limit=0", "?limit=1001", "?after_sequence=-1", "?after_sequence=x"} {
		if code, _ := getSessionSamples(t, base+q, testAdminToken); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", q, code)
		}
	}
}
