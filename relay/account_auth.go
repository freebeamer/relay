package relay

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/freebeamer/accounts/pkg/token"
)

// AccountTokens verifies FreeBeamer accounts access tokens;
// *token.RemoteVerifier in production.
type AccountTokens interface {
	Verify(ctx context.Context, raw string) (token.Claims, error)
}

const accountContextKey contextKey = "relay.account"

// requireOperator guards the operator surface (live feed, catalog,
// clients, pairing links). It accepts the admin token, and, when the
// relay is configured with accounts and its garage, an accounts access
// token for that garage that grants right. A device session token
// satisfies neither.
func requireOperator(cfg Config, right string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := bearerToken(r)
		if raw == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		if subtle.ConstantTimeCompare([]byte(raw), []byte(cfg.AdminToken)) == 1 {
			next(w, r)
			return
		}
		if cfg.AccountTokens == nil || cfg.GarageID == "" {
			writeError(w, http.StatusUnauthorized, "invalid admin token")
			return
		}
		claims, err := cfg.AccountTokens.Verify(r.Context(), raw)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		if claims.GarageID != cfg.GarageID {
			writeError(w, http.StatusForbidden, "this relay belongs to another garage")
			return
		}
		if !claims.Has(right) {
			writeError(w, http.StatusForbidden, "requires "+right)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), accountContextKey, claims)))
	}
}

// accountFromContext is the account an operator request was made with,
// if it wasn't the admin token.
func accountFromContext(ctx context.Context) (token.Claims, bool) {
	claims, ok := ctx.Value(accountContextKey).(token.Claims)
	return claims, ok
}
