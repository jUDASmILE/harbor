package migration

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/goharbor/harbor/src/common/utils"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestEnsureSecretColumnCapacity(t *testing.T) {
	dsn := os.Getenv("CBOM_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("CBOM_TEST_PG_DSN is not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"CREATE TEMP TABLE properties (id bigint PRIMARY KEY, v text)",
		"CREATE TEMP TABLE oidc_user (id bigint PRIMARY KEY, secret varchar(255), token text)",
		"CREATE TEMP TABLE registry (id bigint PRIMARY KEY, access_secret varchar(4096))",
		"CREATE TEMP TABLE scanner_registration (id bigint PRIMARY KEY, access_cred varchar(512))",
		"CREATE TEMP TABLE p2p_preheat_instance (id bigint PRIMARY KEY, auth_data text)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// These values must not be read, decrypted, or rewritten by schema expansion.
	const legacy = "<enc-v1>existing-data"
	for _, q := range []string{
		"INSERT INTO properties VALUES (1, $1)",
		"INSERT INTO oidc_user VALUES (1, $1::text, $1::text)",
		"INSERT INTO registry VALUES (1, $1)",
		"INSERT INTO scanner_registration VALUES (1, $1)",
		"INSERT INTO p2p_preheat_instance VALUES (1, $1)",
	} {
		if _, err := db.Exec(q, legacy); err != nil {
			t.Fatal(err)
		}
	}
	if err := ensureSecretColumnCapacity(db); err != nil {
		t.Fatal(err)
	}
	if err := ensureSecretColumnCapacity(db); err != nil {
		t.Fatalf("second schema check: %v", err)
	}
	for _, q := range []string{
		"SELECT v FROM properties WHERE id=1",
		"SELECT secret FROM oidc_user WHERE id=1",
		"SELECT token FROM oidc_user WHERE id=1",
		"SELECT access_secret FROM registry WHERE id=1",
		"SELECT access_cred FROM scanner_registration WHERE id=1",
		"SELECT auth_data FROM p2p_preheat_instance WHERE id=1",
	} {
		var got string
		if err := db.QueryRow(q).Scan(&got); err != nil || got != legacy {
			t.Fatalf("%s: legacy data changed: %q, %v", q, got, err)
		}
	}
	for _, c := range []struct {
		table, column string
		length        int
	}{
		{"oidc_user", "secret", 240},
		{"registry", "access_secret", 3070},
		{"scanner_registration", "access_cred", 380},
	} {
		value, err := utils.ReversibleEncrypt(strings.Repeat("x", c.length), "1234567890123456")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE "+c.table+" SET "+c.column+"=$1 WHERE id=1", value); err != nil {
			t.Fatalf("expanded %s.%s: %v", c.table, c.column, err)
		}
	}
}
