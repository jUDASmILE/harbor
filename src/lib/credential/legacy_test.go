package credential

import (
	"context"
	"crypto/fips140"
	"os"
	"testing"

	beeorm "github.com/beego/beego/v2/client/orm"
	"github.com/goharbor/harbor/src/common/utils"
	harbororm "github.com/goharbor/harbor/src/lib/orm"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestShortSaltMigration(t *testing.T) {
	dsn := os.Getenv("CBOM_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("CBOM_TEST_PG_DSN is not set")
	}
	if err := beeorm.RegisterDriver("pgx", beeorm.DRPostgres); err != nil {
		t.Fatal(err)
	}
	if err := beeorm.RegisterDataBase("default", "pgx", dsn); err != nil {
		t.Fatal(err)
	}
	db, err := beeorm.GetDB("default")
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TEMP TABLE harbor_user (user_id integer PRIMARY KEY, salt text NOT NULL, password text NOT NULL, password_version text NOT NULL, deleted boolean NOT NULL)",
		"CREATE TEMP TABLE robot (id bigint PRIMARY KEY, salt text NOT NULL, secret text NOT NULL, disabled boolean NOT NULL)",
	} {
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	db.SetMaxOpenConns(1)
	var oldHash string
	fips140.WithoutEnforcement(func() { oldHash, err = utils.EncryptChecked("test-password", "salt", utils.SHA256) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO harbor_user VALUES (1, 'salt', $1, 'sha256', false)", oldHash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO robot VALUES (1, 'salt', $1, false)", oldHash); err != nil {
		t.Fatal(err)
	}
	ctx := harbororm.NewContext(context.Background(), beeorm.NewOrm())
	if ok, err := VerifyUser(ctx, 1, "wrong", "salt", utils.SHA256, oldHash); err != nil || ok {
		t.Fatalf("wrong password: %v %v", ok, err)
	}
	if ok, err := VerifyUser(ctx, 1, "test-password", "salt", utils.SHA256, oldHash); err != nil || !ok {
		t.Fatalf("user upgrade: %v %v", ok, err)
	}
	var salt, hash, version string
	if err := db.QueryRow("SELECT salt, password, password_version FROM harbor_user WHERE user_id = 1").Scan(&salt, &hash, &version); err != nil {
		t.Fatal(err)
	}
	if len(salt) != 32 || version != utils.SHA256 {
		t.Fatal("user was not upgraded")
	}
	if ok, _, err := utils.VerifyPassword("test-password", salt, version, hash); err != nil || !ok {
		t.Fatal("upgraded user cannot log in", err)
	}
	if ok, err := VerifyUser(ctx, 1, "test-password", "salt", utils.SHA256, oldHash); err != nil || !ok {
		t.Fatalf("concurrent user upgrade: %v %v", ok, err)
	}
	if ok, err := VerifyRobot(ctx, 1, "test-password", "salt", oldHash); err != nil || !ok {
		t.Fatalf("robot upgrade: %v %v", ok, err)
	}
	if err := db.QueryRow("SELECT salt, secret FROM robot WHERE id = 1").Scan(&salt, &hash); err != nil {
		t.Fatal(err)
	}
	if len(salt) != 32 {
		t.Fatal("robot was not upgraded")
	}
	if ok, _, err := utils.VerifyPassword("test-password", salt, utils.SHA256, hash); err != nil || !ok {
		t.Fatal("upgraded robot cannot log in", err)
	}
	if ok, err := VerifyRobot(ctx, 1, "test-password", "salt", oldHash); err != nil || !ok {
		t.Fatalf("concurrent robot upgrade: %v %v", ok, err)
	}
	if _, err := db.Exec("UPDATE robot SET secret = 'changed' WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyRobot(ctx, 1, "test-password", "salt", oldHash); err != nil || ok {
		t.Fatalf("stale secret accepted after reset: %v %v", ok, err)
	}
}
