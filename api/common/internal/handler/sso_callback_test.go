package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuesoftinc/expendit/api/common/internal/auth"
	"github.com/cuesoftinc/expendit/api/common/internal/cache"
)

type countingSignIn struct{ calls atomic.Int32 }

func (c *countingSignIn) SignIn(context.Context, *auth.Identity) (string, error) {
	c.calls.Add(1)
	return "user-1", nil
}

type countingHandoffStore struct{ creates atomic.Int32 }

func (s *countingHandoffStore) Create(context.Context, auth.NewHandoff) error {
	s.creates.Add(1)
	return nil
}

func (*countingHandoffStore) WithLocked(context.Context, string, string, func(*auth.Handoff) error) error {
	return auth.ErrHandoffNotFound
}

func (*countingHandoffStore) DeleteExpired(context.Context, time.Time, int) error { return nil }

// googleStandIn answers the token and userinfo calls with the given profile.
func googleStandIn(t *testing.T, userinfo string) *auth.Google {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(userinfo))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return auth.NewGoogle("client", "secret").WithEndpoints(srv.URL+"/token", srv.URL+"/userinfo")
}

func TestGoogleCallbackUnconfirmedAddressStopsBeforeSignIn(t *testing.T) {
	s := newSSO()
	s.Google = googleStandIn(t, `{"sub":"123","email":"ada@example.com","email_verified":false}`)
	users, handoffs := &countingSignIn{}, &countingHandoffStore{}
	s.Users = users
	s.Handoffs = auth.NewHandoffs(handoffs, auth.NewTokens("secret", time.Hour), "secret", slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err := s.Store.Set(context.Background(), cache.SSOStateKey("st"), ssoState{CodeVerifier: strings.Repeat("v", 43)}, time.Minute); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/cb?state=st&code=c", nil)
	req.AddCookie(&http.Cookie{Name: "oauth_state", Value: "st"})
	s.GoogleCallback(rec, req)

	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, "https://app.example.com/auth/callback?") || !strings.Contains(loc, "error=sso_failed") {
		t.Fatalf("want the generic sso_failed redirect, got %d %s", rec.Code, loc)
	}
	if strings.Contains(loc, "handoff=") || cookieNamed(rec, handoffCookieName) != nil {
		t.Fatalf("no handoff may reach the browser: %s", loc)
	}
	if n := users.calls.Load(); n != 0 {
		t.Fatalf("SignIn called %d times", n)
	}
	if n := handoffs.creates.Load(); n != 0 {
		t.Fatalf("handoff created %d times", n)
	}
}
