package migration

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/fips140"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"

	beeorm "github.com/beego/beego/v2/client/orm"
	"github.com/goharbor/harbor/src/common/utils"
	"github.com/goharbor/harbor/src/lib/config"
)

// MigrateEncryptedSecrets migrates v1 values before the core serves requests.
// All updates and schema changes commit together. Re-running is safe.
func MigrateEncryptedSecrets() error {
	db, err := beeorm.GetDB("default")
	if err != nil {
		return err
	}
	key, err := config.SecretKey()
	if err != nil {
		return err
	}
	return migrateEncryptedSecrets(db, key)
}

type secretColumn struct{ table, id, column string }

var secretColumns = []secretColumn{
	{"properties", "id", "v"},
	{"oidc_user", "id", "secret"},
	{"oidc_user", "id", "token"},
	{"registry", "id", "access_secret"},
	{"scanner_registration", "id", "access_cred"},
	{"p2p_preheat_instance", "id", "auth_data"},
}

func migrateEncryptedSecrets(db *sql.DB, key string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Core replicas must not migrate concurrently.
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(1738872261)"); err != nil {
		return err
	}
	// Avoid taking ACCESS EXCLUSIVE locks or requiring DDL privileges after
	// the one-time column expansion has already completed.
	for _, c := range []secretColumn{
		{table: "oidc_user", column: "secret"},
		{table: "registry", column: "access_secret"},
		{table: "scanner_registration", column: "access_cred"},
	} {
		var columnType string
		err := tx.QueryRow(`SELECT format_type(a.atttypid, a.atttypmod)
			FROM pg_attribute a WHERE a.attrelid = to_regclass($1)
			AND a.attname = $2 AND a.attnum > 0 AND NOT a.attisdropped`, c.table, c.column).Scan(&columnType)
		if err != nil {
			return fmt.Errorf("inspect %s.%s: %w", c.table, c.column, err)
		}
		if columnType != "text" {
			statement := fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE text", c.table, c.column)
			if _, err := tx.Exec(statement); err != nil {
				return fmt.Errorf("expand %s.%s: %w", c.table, c.column, err)
			}
		}
	}
	for _, c := range secretColumns {
		query := fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s LIKE $1 FOR UPDATE", c.id, c.column, c.table, c.column)
		rows, err := tx.Query(query, utils.EncryptHeaderV1+"%")
		if err != nil {
			return fmt.Errorf("select %s.%s: %w", c.table, c.column, err)
		}
		type row struct {
			id    int64
			value string
		}
		var values []row
		for rows.Next() {
			var v row
			if err := rows.Scan(&v.id, &v.value); err != nil {
				rows.Close()
				return err
			}
			values = append(values, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, v := range values {
			plain, err := decryptLegacy(v.value, key)
			if err != nil {
				return fmt.Errorf("decrypt %s.%s row %d: %w", c.table, c.column, v.id, err)
			}
			encrypted, err := utils.ReversibleEncrypt(plain, key)
			if err != nil {
				return fmt.Errorf("encrypt %s.%s row %d: %w", c.table, c.column, v.id, err)
			}
			query := fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", c.table, c.column, c.id)
			if _, err := tx.Exec(query, encrypted, v.id); err != nil {
				return fmt.Errorf("update %s.%s row %d: %w", c.table, c.column, v.id, err)
			}
		}
	}
	return tx.Commit()
}

// Legacy CFB is unauthenticated and cannot establish that the key is correct.
func decryptLegacy(value, key string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, utils.EncryptHeaderV1))
	if err != nil {
		return "", err
	}
	if len(data) < aes.BlockSize {
		return "", fmt.Errorf("legacy ciphertext is too short")
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}
	plain := make([]byte, len(data)-aes.BlockSize)
	fips140.WithoutEnforcement(func() { cipher.NewCFBDecrypter(block, data[:aes.BlockSize]).XORKeyStream(plain, data[aes.BlockSize:]) })
	return string(plain), nil
}
