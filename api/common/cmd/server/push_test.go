package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/middleware"
)

type fakeVerifier struct {
	claims   middleware.SchedulerClaims
	err      error
	audience string
}

func (f *fakeVerifier) Verify(_ context.Context, _, audience string) (middleware.SchedulerClaims, error) {
	f.audience = audience
	return f.claims, f.err
}

const pushInvoker = "expendit-pubsub-push@proj.iam.gserviceaccount.com"

// An empty JSON object as data: an event that is not ours, so the router
// acks without touching storage or the contract.
const notOursPush = `{"message":{"data":"e30=","messageId":"m1"},"subscription":"s"}`

func pushServer(v middleware.SchedulerVerifier, audience string, invokers ...string) (http.Handler, *int) {
	flushed := 0
	routers := map[string]*bus.Router{
		bus.TopicUploads: bus.NewRouter(bus.TopicUploads, nil, nil, nil),
		bus.TopicResults: bus.NewRouter(bus.TopicResults, nil, nil, nil),
	}
	mux := http.NewServeMux()
	for _, r := range pushRoutes(v, audience, invokers, routers, func(context.Context) { flushed++ }) {
		mux.Handle(r.Pattern, r.Handler)
	}
	return mux, &flushed
}

func TestPushRoutesAreGuardedByTheInvokerList(t *testing.T) {
	cases := []struct {
		name     string
		audience string
		invokers []string
		header   string
		verifier *fakeVerifier
		want     int
	}{
		{"no token", "https://svc", []string{pushInvoker}, "", &fakeVerifier{}, http.StatusUnauthorized},
		{"bad token", "https://svc", []string{pushInvoker}, "Bearer t", &fakeVerifier{err: errors.New("bad")}, http.StatusUnauthorized},
		{"wrong email", "https://svc", []string{pushInvoker}, "Bearer t", &fakeVerifier{claims: middleware.SchedulerClaims{Email: "x@y.io", EmailVerified: true}}, http.StatusForbidden},
		{"email not verified", "https://svc", []string{pushInvoker}, "Bearer t", &fakeVerifier{claims: middleware.SchedulerClaims{Email: pushInvoker}}, http.StatusForbidden},
		{"no invokers configured", "https://svc", nil, "Bearer t", &fakeVerifier{}, http.StatusServiceUnavailable},
		{"push service account", "https://svc", []string{pushInvoker}, "Bearer t", &fakeVerifier{claims: middleware.SchedulerClaims{Email: pushInvoker, EmailVerified: true}}, http.StatusNoContent},
	}
	for _, tc := range cases {
		for _, path := range []string{"/internal/pubsub/uploads", "/internal/pubsub/results"} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				h, flushed := pushServer(tc.verifier, tc.audience, tc.invokers...)
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(notOursPush))
				if tc.header != "" {
					req.Header.Set("Authorization", tc.header)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != tc.want {
					t.Fatalf("status %d, want %d", rec.Code, tc.want)
				}
				if tc.want != http.StatusNoContent && *flushed != 0 {
					t.Fatal("a rejected call must not publish anything")
				}
				if tc.want == http.StatusNoContent && tc.verifier.audience != "https://svc" {
					t.Fatalf("token audience %q, want the service URL", tc.verifier.audience)
				}
			})
		}
	}
}
