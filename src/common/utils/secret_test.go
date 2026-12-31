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
	"strings"
	"testing"
)

func TestReversibleSecretFormats(t *testing.T) {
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
