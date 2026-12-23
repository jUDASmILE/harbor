// Copyright Project Harbor Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/fips140"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/sha1" // nolint:gosec // G505: blocklisted import kept for legacy PBKDF2-SHA1 password verification only
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"strings"
)

const (
	// EncryptHeaderV1 ...
	EncryptHeaderV1 = "<enc-v1>"
	// EncryptHeaderV2 identifies authenticated AES-GCM ciphertext.
	EncryptHeaderV2 = "<enc-v2>"
	// SHA1 is the name of sha1 hash alg
	SHA1 = "sha1"
	// SHA256 is the name of sha256 hash alg
	SHA256 = "sha256"
	// PBKDF2SHA256 is the password hashing version used for all newly created
	// or updated user passwords. It uses PBKDF2-HMAC-SHA256 with a high
	// iteration count (pbkdf2Iterations) following current OWASP guidance.
	PBKDF2SHA256 = "pbkdf2_sha256"
)

const (
	// legacyPBKDF2Iterations is the iteration count used by credentials hashed
	// with PasswordVersion SHA1 or SHA256. It is retained ONLY to verify
	// pre-existing credentials and must not be used for new secrets.
	legacyPBKDF2Iterations = 4096
	// pbkdf2Iterations is the OWASP-recommended minimum iteration count for
	// PBKDF2-HMAC-SHA256, used for all newly created/updated user passwords
	// (PasswordVersion == PBKDF2SHA256).
	pbkdf2Iterations = 600000
)

// HashAlg maps a password version to the hash function we use for it.
//
// We only keep SHA1 around so that old users can still log in. Their passwords
// were hashed with PBKDF2-HMAC-SHA1 (PasswordVersion == SHA1) back in the day,
// so we need it to check those credentials. Anything new goes through
// PBKDF2-HMAC-SHA256 with a high iteration count instead (see
// pkg/user/manager.go). Please don't use SHA1 to hash any new secrets.
var HashAlg = map[string]func() hash.Hash{
	SHA1:         sha1.New, // nolint:gosec // G401/G505: weak hash kept only for legacy PBKDF2 password verification
	SHA256:       sha256.New,
	PBKDF2SHA256: sha256.New,
}

// pbkdf2Params picks the right hash function and PBKDF2 iteration count for a
// given credential version. New passwords get the strong iteration count, while
// the older SHA1/SHA256 ones stick with their original count so we can still
// verify existing credentials (both user passwords and robot secrets).
func pbkdf2Params(version string) (func() hash.Hash, int) {
	alg, ok := HashAlg[version]
	if !ok {
		// Unknown/new version: use the strongest scheme, i.e. SHA-256 with the
		// high iteration count, so a bad or typo'd version never falls back to a
		// low work factor.
		return sha256.New, pbkdf2Iterations
	}
	iterations := legacyPBKDF2Iterations
	if version == PBKDF2SHA256 {
		iterations = pbkdf2Iterations
	}
	return alg, iterations
}

// EncryptChecked derives a password hash and reports errors instead of returning an empty hash.
func EncryptChecked(content, salt, encryptAlg string) (string, error) {
	alg, iterations := pbkdf2Params(encryptAlg)
	var key []byte
	var err error
	if encryptAlg == SHA1 {
		fips140.WithoutEnforcement(func() { key, err = pbkdf2.Key(alg, content, []byte(salt), iterations, 16) })
	} else {
		key, err = pbkdf2.Key(alg, content, []byte(salt), iterations, 16)
	}
	if err != nil {
		return "", fmt.Errorf("derive password hash: %w", err)
	}
	return fmt.Sprintf("%x", key), nil
}

// Encrypt is retained for compatibility with existing callers.
func Encrypt(content, salt, encryptAlg string) string {
	key, _ := EncryptChecked(content, salt, encryptAlg)
	return key
}

// VerifyPassword verifies an existing password hash. The sole short-salt
// exception is for legacy SHA-256 credentials, so successful callers can
// replace them with an approved salt immediately.
func VerifyPassword(content, salt, version, stored string) (bool, bool, error) {
	if stored == "" {
		return false, false, nil
	}
	legacy := version == SHA256 && len(salt) < 16
	var calculated string
	var err error
	if legacy {
		fips140.WithoutEnforcement(func() { calculated, err = EncryptChecked(content, salt, version) })
	} else {
		calculated, err = EncryptChecked(content, salt, version)
	}
	if err != nil {
		return false, false, err
	}
	return subtle.ConstantTimeCompare([]byte(calculated), []byte(stored)) == 1, legacy, nil
}

// secretAEAD derives a domain-separated AES-256 key from the existing Harbor key.
// Derivation does not increase the entropy of the original key.
func secretAEAD(key string) (cipher.AEAD, error) {
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, fmt.Errorf("invalid secret key length: %d", len(key))
	}
	derived, err := hkdf.Key(sha256.New, []byte(key), nil, "harbor stored secrets v2", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// ReversibleEncrypt encrypts new secrets using authenticated AES-256-GCM.
func ReversibleEncrypt(str, key string) (string, error) {
	if len(str) > 64*1024*1024 {
		return "", errors.New("str value too large")
	}
	aead, err := secretAEAD(key)
	if err != nil {
		return "", err
	}
	ciphertext := aead.Seal(nil, nil, []byte(str), []byte(EncryptHeaderV2))
	return EncryptHeaderV2 + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// ReversibleDecrypt supports authenticated v2, legacy v1, and base64 values.
func ReversibleDecrypt(str, key string) (string, error) {
	if strings.HasPrefix(str, EncryptHeaderV2) {
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(str, EncryptHeaderV2))
		if err != nil {
			return "", err
		}
		aead, err := secretAEAD(key)
		if err != nil {
			return "", err
		}
		plaintext, err := aead.Open(nil, nil, data, []byte(EncryptHeaderV2))
		if err != nil {
			return "", err
		}
		return string(plaintext), nil
	}
	if strings.HasPrefix(str, EncryptHeaderV1) {
		return decryptLegacyV1(strings.TrimPrefix(str, EncryptHeaderV1), key)
	}
	return decodeB64(str)
}

func decodeB64(str string) (string, error) {
	cipherText, err := base64.StdEncoding.DecodeString(str)
	return string(cipherText), err
}

// decryptLegacyV1 exists only to read secrets written before v2. CFB is outside
// the validated Go module; its use requires a separately approved exception.
func decryptLegacyV1(value, key string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", err
	}
	if len(data) < aes.BlockSize {
		return "", errors.New("legacy ciphertext is too short")
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}
	plain := make([]byte, len(data)-aes.BlockSize)
	fips140.WithoutEnforcement(func() {
		cipher.NewCFBDecrypter(block, data[:aes.BlockSize]).XORKeyStream(plain, data[aes.BlockSize:])
	})
	return string(plain), nil
}
