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
