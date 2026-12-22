package migration

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/fips140"
	"database/sql"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/goharbor/harbor/src/common/utils"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestEncryptedSecretsMigration(t *testing.T) {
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
	key := "1234567890123456"
	legacy := func(plain string) string {
		block, err := aes.NewCipher([]byte(key))
		if err != nil {
			t.Fatal(err)
		}
		data := append(make([]byte, aes.BlockSize), []byte(plain)...)
		fips140.WithoutEnforcement(func() {
			cipher.NewCFBEncrypter(block, data[:aes.BlockSize]).XORKeyStream(data[aes.BlockSize:], data[aes.BlockSize:])
		})
		return utils.EncryptHeaderV1 + base64.StdEncoding.EncodeToString(data)
	}
	expected := "old secret"
	for _, c := range secretColumns {
		q := "INSERT INTO " + c.table + " (id, " + c.column + ") VALUES (1, $1) ON CONFLICT (id) DO UPDATE SET " + c.column + " = EXCLUDED." + c.column
		if _, err := db.Exec(q, legacy(expected)); err != nil {
			t.Fatal(err)
		}
	}
	// A malformed value fails the entire migration and leaves all prior data intact.
	if _, err := db.Exec("UPDATE p2p_preheat_instance SET auth_data = '<enc-v1>broken'"); err != nil {
		t.Fatal(err)
	}
	if err := migrateEncryptedSecrets(db, key); err == nil {
		t.Fatal("corrupt data accepted")
	}
	var v string
	if err := db.QueryRow("SELECT v FROM properties WHERE id=1").Scan(&v); err != nil || !strings.HasPrefix(v, utils.EncryptHeaderV1) {
		t.Fatal("failed transaction did not roll back", err)
	}
	if _, err := db.Exec("UPDATE p2p_preheat_instance SET auth_data = $1", legacy(expected)); err != nil {
		t.Fatal(err)
	}
	if err := migrateEncryptedSecrets(db, key); err != nil {
		t.Fatal(err)
	}
	for _, c := range secretColumns {
		if err := db.QueryRow("SELECT " + c.column + " FROM " + c.table + " WHERE id=1").Scan(&v); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(v, utils.EncryptHeaderV2) {
			t.Fatalf("%s.%s not migrated", c.table, c.column)
		}
		plain, err := utils.ReversibleDecrypt(v, key)
		if err != nil || plain != expected {
			t.Fatalf("%s.%s: decrypted data mismatch: %v", c.table, c.column, err)
		}
	}
	if err := migrateEncryptedSecrets(db, key); err != nil {
		t.Fatal("retry failed", err)
	}
	long, err := utils.ReversibleEncrypt(strings.Repeat("x", 240), key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE oidc_user SET secret=$1 WHERE id=1", long); err != nil {
		t.Fatal("column too short after migration", err)
	}
}
