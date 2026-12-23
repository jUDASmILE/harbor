package migration

import (
	"database/sql"
	"fmt"

	beeorm "github.com/beego/beego/v2/client/orm"
)

// EnsureSecretColumnCapacity expands columns for v2 ciphertext without changing stored values.
func EnsureSecretColumnCapacity() error {
	db, err := beeorm.GetDB("default")
	if err != nil {
		return err
	}
	return ensureSecretColumnCapacity(db)
}

type secretColumn struct{ table, column string }

func ensureSecretColumnCapacity(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize schema changes across Core replicas.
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
	return tx.Commit()
}
