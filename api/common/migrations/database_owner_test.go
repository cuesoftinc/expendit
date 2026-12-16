package migrations

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5"
)

const databaseOwnerMigration = "0009_database_owner.sql"

// The migration runs as the role the service connects as. It hands the database to that role only when Postgres
// would allow it, so a role that may not leaves the owner alone and never fails the start.
func TestDatabaseOwnerMigrationHandsTheDatabaseOverOnlyWhenAllowed(t *testing.T) {
	ctx := context.Background()
	// CI hands over its Postgres service container; only a bare local run downloads an embedded server.
	superURL := os.Getenv("TEST_DATABASE_URL")
	if superURL == "" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := uint32(listener.Addr().(*net.TCPAddr).Port)
		_ = listener.Close()
		dir := t.TempDir()
		pg := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().Port(port).
			RuntimePath(filepath.Join(dir, "run")).DataPath(filepath.Join(dir, "data")).StartTimeout(2 * time.Minute))
		if err := pg.Start(); err != nil {
			t.Fatalf("embedded postgres: %v", err)
		}
		t.Cleanup(func() { _ = pg.Stop() })
		superURL = fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", port)
	}

	// Names are unique per run because roles live in the cluster, which a shared service container keeps.
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	admin, svc, db := "owner_admin_"+suffix, "owner_svc_"+suffix, "owner_db_"+suffix

	conn, err := pgx.Connect(ctx, superURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	t.Cleanup(func() {
		for _, q := range []string{`DROP DATABASE IF EXISTS ` + db, `DROP ROLE IF EXISTS ` + svc, `DROP ROLE IF EXISTS ` + admin} {
			_, _ = conn.Exec(ctx, q)
		}
	})
	for _, q := range []string{`CREATE ROLE ` + admin, `CREATE ROLE ` + svc, `CREATE DATABASE ` + db + ` OWNER ` + admin} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgx.ParseConfig(superURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = db
	session, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close(ctx) })
	body, err := os.ReadFile(databaseOwnerMigration)
	if err != nil {
		t.Fatal(err)
	}
	runAsService := func(step string) {
		t.Helper()
		for _, q := range []string{`SET ROLE ` + svc, string(body), `RESET ROLE`} {
			if _, err := session.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", step, err)
			}
		}
	}
	ownerOf := func() string {
		var got string
		if err := session.QueryRow(ctx, `SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_database()`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	grant := func(q string) {
		t.Helper()
		if _, err := session.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	runAsService("a role outside the owner")
	if got := ownerOf(); got != admin {
		t.Fatalf("a role that is not the owner's member changed the owner to %s", got)
	}
	grant(`GRANT ` + admin + ` TO ` + svc)
	runAsService("a member that may not create databases")
	if got := ownerOf(); got != admin {
		t.Fatalf("a member without CREATEDB changed the owner to %s", got)
	}
	grant(`ALTER ROLE ` + svc + ` CREATEDB`)
	runAsService("a member that may create databases")
	if got := ownerOf(); got != svc {
		t.Fatalf("the owner is %s, want the connecting role %s", got, svc)
	}
	runAsService("a rerun by the owner")
	if got := ownerOf(); got != svc {
		t.Fatalf("a rerun changed the owner to %s", got)
	}
}
