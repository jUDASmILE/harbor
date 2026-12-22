// Package credential upgrades short-salt password hashes on successful login.
package credential

import (
	"context"
	"fmt"

	"github.com/goharbor/harbor/src/common/utils"
	"github.com/goharbor/harbor/src/lib/orm"
)

// VerifyUser verifies the password and atomically replaces a short-salt hash.
func VerifyUser(ctx context.Context, id int, password, salt, version, hash string) (bool, error) {
	return verify(ctx, "user", int64(id), password, salt, version, hash)
}

// VerifyRobot verifies the robot secret and atomically replaces a short-salt hash.
func VerifyRobot(ctx context.Context, id int64, password, salt, hash string) (bool, error) {
	return verify(ctx, "robot", id, password, salt, utils.SHA256, hash)
}

func verify(ctx context.Context, kind string, id int64, password, salt, version, hash string) (bool, error) {
	ok, legacy, err := utils.VerifyPassword(password, salt, version, hash)
	if err != nil || !ok || !legacy {
		return ok, err
	}
	newSalt, err := utils.GenerateRandomStringOrError()
	if err != nil {
		return false, err
	}
	newVersion := version
	newHash, err := utils.EncryptChecked(password, newSalt, newVersion)
	if err != nil {
		return false, err
	}
	db, err := orm.FromContext(ctx)
	if err != nil {
		return false, err
	}
	var result interface{ RowsAffected() (int64, error) }
	if kind == "user" {
		result, err = db.Raw("UPDATE harbor_user SET salt = ?, password = ?, password_version = ? WHERE user_id = ? AND salt = ? AND password = ? AND password_version = ? AND deleted = false", newSalt, newHash, newVersion, id, salt, hash, version).Exec()
	} else {
		result, err = db.Raw("UPDATE robot SET salt = ?, secret = ? WHERE id = ? AND salt = ? AND secret = ? AND disabled = false", newSalt, newHash, id, salt, hash).Exec()
	}
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 1 {
		return true, nil
	}
	// Another login or password reset won the race. Re-check the current hash,
	// never restore the stale credential.
	if kind == "user" {
		err = db.Raw("SELECT salt, password, password_version FROM harbor_user WHERE user_id = ? AND deleted = false", id).QueryRow(&salt, &hash, &version)
	} else {
		err = db.Raw("SELECT salt, secret FROM robot WHERE id = ? AND disabled = false", id).QueryRow(&salt, &hash)
	}
	if err != nil {
		return false, fmt.Errorf("reload credential after concurrent update: %w", err)
	}
	ok, _, err = utils.VerifyPassword(password, salt, version, hash)
	return ok, err
}
