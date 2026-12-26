package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cuesoftinc/expendit/api/common/internal/auth"
	"github.com/cuesoftinc/expendit/api/common/internal/repository"
)

func (e *env) googleSub(t *testing.T, userID string) string {
	t.Helper()
	var sub string
	err := e.db.AsSystem(context.Background(), func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT google_sub FROM app_user WHERE id = $1`, userID).Scan(&sub)
	})
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

func TestGoogleSignInLinking(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	// Existing link is kept: a different Google account with the same
	// address (any case) does not sign in as this user.
	ada := e.signIn(t, "100000000000000000001", "ada@example.com")
	for _, email := range []string{"ada@example.com", "ADA@Example.com"} {
		_, err := e.identity.SignIn(ctx, &auth.Identity{UID: "100000000000000000002", Email: email, Name: "Other"})
		if !errors.Is(err, repository.ErrLinkedToOtherAccount) {
			t.Fatalf("%s: want ErrLinkedToOtherAccount, got %v", email, err)
		}
	}
	if got := e.googleSub(t, ada.UserID); got != "100000000000000000001" {
		t.Fatalf("existing link changed to %q", got)
	}
	again := e.signIn(t, "100000000000000000001", "ada@example.com")
	if again.UserID != ada.UserID {
		t.Fatalf("same Google account must reach the same user: %s vs %s", again.UserID, ada.UserID)
	}

	// A row still keyed by an id from before Google sign-in links on its
	// first Google sign-in by the same address.
	var legacyID string
	err := e.db.AsSystem(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO app_user (google_sub, email, name) VALUES ('Xq3LegacyFirebaseUid0000abcd', 'grace@example.com', 'Grace') RETURNING id`).Scan(&legacyID)
	})
	if err != nil {
		t.Fatal(err)
	}
	userID, err := e.identity.SignIn(ctx, &auth.Identity{UID: "100000000000000000003", Email: "Grace@example.com", Name: "Grace"})
	if err != nil {
		t.Fatal(err)
	}
	if userID != legacyID || e.googleSub(t, legacyID) != "100000000000000000003" {
		t.Fatalf("legacy row not linked: user %s, sub %q", userID, e.googleSub(t, legacyID))
	}
	// Once linked, it is kept like any other link.
	if _, err := e.identity.SignIn(ctx, &auth.Identity{UID: "100000000000000000004", Email: "grace@example.com"}); !errors.Is(err, repository.ErrLinkedToOtherAccount) {
		t.Fatalf("want ErrLinkedToOtherAccount after linking, got %v", err)
	}

	// A pending invite for a linked address stays pending when another
	// Google account signs in with that address.
	host := e.signIn(t, "100000000000000000006", "host@example.com")
	linda := e.signIn(t, "100000000000000000007", "linda@example.com")
	err = e.db.AsSystem(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO org_member (org_id, user_id, email, role, status) VALUES ($1, NULL, 'linda@example.com', 'member', 'pending')`, host.OrgID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.identity.SignIn(ctx, &auth.Identity{UID: "100000000000000000008", Email: "linda@example.com"}); !errors.Is(err, repository.ErrLinkedToOtherAccount) {
		t.Fatalf("want ErrLinkedToOtherAccount, got %v", err)
	}
	var status string
	var inviteUser *string
	err = e.db.AsSystem(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT status, user_id::text FROM org_member WHERE org_id = $1 AND lower(email) = 'linda@example.com'`, host.OrgID).Scan(&status, &inviteUser)
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != "pending" || inviteUser != nil {
		t.Fatalf("invite must stay pending with no user: status %q, user %v", status, inviteUser)
	}
	if got := e.googleSub(t, linda.UserID); got != "100000000000000000007" {
		t.Fatalf("existing link changed to %q", got)
	}

	// An all-digit id from before Google sign-in is treated as a Google
	// subject and kept.
	var digitsID string
	err = e.db.AsSystem(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO app_user (google_sub, email, name) VALUES ('987654321', 'digits@example.com', 'Digits') RETURNING id`).Scan(&digitsID)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.identity.SignIn(ctx, &auth.Identity{UID: "100000000000000000009", Email: "digits@example.com"}); !errors.Is(err, repository.ErrLinkedToOtherAccount) {
		t.Fatalf("want ErrLinkedToOtherAccount for an all-digit id, got %v", err)
	}
	if got := e.googleSub(t, digitsID); got != "987654321" {
		t.Fatalf("all-digit id changed to %q", got)
	}

	// A new address still creates a new user.
	if fresh := e.signIn(t, "100000000000000000005", "new@example.com"); fresh.UserID == ada.UserID || fresh.UserID == legacyID {
		t.Fatal("a new address must create its own user")
	}
}
