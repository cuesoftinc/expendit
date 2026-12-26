package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func googleStub(t *testing.T, userinfo string) *Google {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.PostForm.Get("code_verifier") != "verifier" || r.PostForm.Get("grant_type") != "authorization_code" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at"}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(userinfo))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	g := NewGoogle("id", "secret")
	g.tokenURL = srv.URL + "/token"
	g.userinfoURL = srv.URL + "/userinfo"
	return g
}

func TestExchangeCodeAcceptsConfirmedAddress(t *testing.T) {
	for _, verified := range []string{`true`, `"true"`} {
		g := googleStub(t, `{"sub":"123","email":"ada@example.com","email_verified":`+verified+`,"name":"Ada"}`)
		id, err := g.ExchangeCode(context.Background(), "code", "http://localhost/cb", "verifier")
		if err != nil {
			t.Fatalf("email_verified=%s: %v", verified, err)
		}
		if id.UID != "123" || id.Email != "ada@example.com" || id.Name != "Ada" {
			t.Fatalf("identity = %+v", id)
		}
	}
}

func TestExchangeCodeUnconfirmedAddressIsRefused(t *testing.T) {
	for name, info := range map[string]string{
		"false":        `{"sub":"123","email":"ada@example.com","email_verified":false}`,
		"string false": `{"sub":"123","email":"ada@example.com","email_verified":"false"}`,
		"missing":      `{"sub":"123","email":"ada@example.com"}`,
		"null":         `{"sub":"123","email":"ada@example.com","email_verified":null}`,
	} {
		g := googleStub(t, info)
		id, err := g.ExchangeCode(context.Background(), "code", "http://localhost/cb", "verifier")
		if !errors.Is(err, ErrEmailNotVerified) || id != nil {
			t.Fatalf("%s: want ErrEmailNotVerified, got %+v %v", name, id, err)
		}
	}
}

func TestExchangeCodeRefusesMissingSubjectOrEmail(t *testing.T) {
	g := googleStub(t, `{"email":"ada@example.com","email_verified":true}`)
	if _, err := g.ExchangeCode(context.Background(), "code", "http://localhost/cb", "verifier"); err == nil {
		t.Fatal("a profile with no subject must be refused")
	}
}
