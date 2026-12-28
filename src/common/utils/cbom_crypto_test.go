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
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func TestCBOMSecretFormats(t *testing.T) {
	key := "1234567890123456"
	first, err := ReversibleEncrypt("secret", key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ReversibleEncrypt("secret", key)
	if err != nil || first == second || !strings.HasPrefix(first, EncryptHeaderV2) {
		t.Fatal("randomized v2 encryption failed", err)
	}
	plain, err := ReversibleDecrypt(first, key)
	if err != nil || plain != "secret" {
		t.Fatal("v2 round trip failed", err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(first, EncryptHeaderV2))
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if _, err := ReversibleDecrypt(EncryptHeaderV2+base64.StdEncoding.EncodeToString(data), key); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if _, err := ReversibleDecrypt(first, "abcdefghijklmnop"); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := ReversibleDecrypt(EncryptHeaderV2+base64.StdEncoding.EncodeToString([]byte{1}), key); err == nil {
		t.Fatal("short ciphertext accepted")
	}
	// Fixture produced by the legacy AES-128-CFB implementation with an all-zero IV.
	legacy := EncryptHeaderV1 + "AAAAAAAAAAAAAAAAAAAAALTQ/ymkHizn1/gmt0M="
	if plain, err := ReversibleDecrypt(legacy, key); err != nil || plain != "legacy secret" {
		t.Fatalf("v1 decryption: got %q, %v", plain, err)
	}
	for _, value := range []string{EncryptHeaderV1 + "%%%", EncryptHeaderV1 + base64.StdEncoding.EncodeToString([]byte{1})} {
		if _, err := ReversibleDecrypt(value, key); err == nil {
			t.Fatal("invalid v1 ciphertext accepted")
		}
	}
	if _, err := ReversibleDecrypt(legacy, "short"); err == nil {
		t.Fatal("invalid v1 key accepted")
	}
}

func TestCBOMPBKDF2Errors(t *testing.T) {
	if !strings.Contains(os.Getenv("GODEBUG"), "fips140=only") {
		t.Skip("requires FIPS mode")
	}
	if hash, err := EncryptChecked("password", "salt", SHA256); err == nil || hash != "" {
		t.Fatal("short salt was accepted")
	}
	hash, err := EncryptChecked("password", strings.Repeat("s", 16), SHA256)
	if err != nil || hash == "" {
		t.Fatal("valid salt rejected", err)
	}
}

func TestCBOMVerifyLegacyShortSalt(t *testing.T) {
	// Existing PBKDF2-SHA256 hash made with a salt shorter than 16 bytes.
	const hash = "c5e478d59288c841aa530db6845c4c8d"
	if ok, err := VerifyPassword("password", "salt", SHA256, hash); err != nil || !ok {
		t.Fatalf("valid legacy password rejected: ok=%t, err=%v", ok, err)
	}
	if ok, err := VerifyPassword("wrong-password", "salt", SHA256, hash); err != nil || ok {
		t.Fatalf("incorrect legacy password: ok=%t, err=%v", ok, err)
	}
}
