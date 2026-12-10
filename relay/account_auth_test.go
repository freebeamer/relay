package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freebeamer/accounts/pkg/token"
	"github.com/freebeamer/core/pkg/relayapi"
	"github.com/gorilla/websocket"
)

type localAccounts struct{ v *token.Verifier }

func (l localAccounts) Verify(_ context.Context, raw string) (token.Claims, error) {
	return l.v.Verify(raw)
}

const testGarage = "5a343888-66c3-44a1-8157-d412e5fe28d6"

func TestOperatorRoutesAcceptAccountTokens(t *testing.T) {
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "relay.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer := token.NewSigner(key)
	server, err := NewServer("127.0.0.1:0", Config{Store: store, AdminToken: testAdminToken,
		AccountTokens: localAccounts{token.NewVerifier(signer.Public())}, GarageID: testGarage})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.httpServer.Handler)
	t.Cleanup(srv.Close)

	sign := func(garage string, rights ...string) string {
		now := time.Now()
		raw, err := signer.Sign(token.Claims{AccountID: "1bbbe6f8-d2a2-4f18-b3e1-c4265bed4609", GarageID: garage, Rights: rights,
			IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix(), ID: "jti"})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	technician := sign(testGarage, "live.read", "live.record")
	manager := sign(testGarage, "live.read", "devices.pair")
	otherGarage := sign("00000000-0000-0000-0000-000000000001", "live.read", "devices.pair")
	expired := func() string {
		raw, _ := signer.Sign(token.Claims{AccountID: "a", GarageID: testGarage, Rights: []string{"live.read"}, IssuedAt: 1, ExpiresAt: 2, ID: "x"})
		return raw
	}()
	_, strangerKey, _ := ed25519.GenerateKey(rand.Reader)
	forged, _ := token.NewSigner(strangerKey).Sign(token.Claims{AccountID: "a", GarageID: testGarage, Rights: []string{"live.read", "devices.pair"},
		IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Minute).Unix(), ID: "y"})

	call := func(method, path, bearer string, body any) int {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+path, &buf)
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	pair := relayapi.PairingLinkRequest{DisplayName: "Bay 2 phone"}
	for _, c := range []struct {
		name, method, path, bearer string
		body                       any
		want                       int
	}{
		{"admin token still works", "GET", "/v1/clients", testAdminToken, nil, 200},
		{"technician reads clients", "GET", "/v1/clients", technician, nil, 200},
		{"technician reads catalog", "GET", "/v1/catalog", technician, nil, 200},
		{"technician reads session samples", "GET", "/v1/sessions/abc/samples", technician, nil, 200},
		{"technician can't pair", "POST", "/v1/pairing-links", technician, pair, 403},
		{"manager pairs", "POST", "/v1/pairing-links", manager, pair, 201},
		{"admin pairs", "POST", "/v1/pairing-links", testAdminToken, pair, 201},
		{"another garage's token", "GET", "/v1/clients", otherGarage, nil, 403},
		{"expired token", "GET", "/v1/clients", expired, nil, 401},
		{"token from another signer", "GET", "/v1/clients", forged, nil, 401},
		{"device logs stay admin-only", "GET", "/v1/logs", manager, nil, 401},
		{"device logs with admin", "GET", "/v1/logs", testAdminToken, nil, 200},
	} {
		if got := call(c.method, c.path, c.bearer, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}

	// The live feed is a WebSocket: same rules.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/live"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": {"Bearer " + technician}})
	if err != nil {
		t.Fatalf("live feed with an account token: %v", err)
	}
	conn.Close()
	if _, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": {"Bearer " + otherGarage}}); err == nil || resp.StatusCode != 403 {
		t.Fatalf("live feed with another garage's token: %v", err)
	}
}

func TestOperatorRoutesWithoutAccountsConfigured(t *testing.T) {
	server, _ := newTestServer(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := token.NewSigner(key).Sign(token.Claims{AccountID: "a", GarageID: testGarage, Rights: []string{"live.read"},
		IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Minute).Unix(), ID: "z"})
	req, _ := http.NewRequest("GET", server.URL+"/v1/clients", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("account token on an admin-only relay: %d", resp.StatusCode)
	}
}
