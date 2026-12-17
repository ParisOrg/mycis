package auth

import (
	"encoding/base64"
	"fmt"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestHashAndComparePassword(t *testing.T) {
	t.Parallel()

	encoded, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}

	ok, err := ComparePassword(encoded, "correct-horse-battery")
	if err != nil || !ok {
		t.Fatalf("expected password match, got ok=%t err=%v", ok, err)
	}

	ok, err = ComparePassword(encoded, "wrong-password")
	if err != nil || ok {
		t.Fatalf("expected password mismatch, got ok=%t err=%v", ok, err)
	}
}

func TestComparePasswordHonorsStoredParameters(t *testing.T) {
	t.Parallel()

	salt := []byte("0123456789abcdef")
	hash := argon2.IDKey([]byte("custom-params-pass"), salt, 2, 32*1024, 2, 32)
	encoded := fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		32*1024,
		2,
		2,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	)

	ok, err := ComparePassword(encoded, "custom-params-pass")
	if err != nil || !ok {
		t.Fatalf("expected match with stored params, got ok=%t err=%v", ok, err)
	}
}

func TestComparePasswordRejectsMalformedHashes(t *testing.T) {
	t.Parallel()

	cases := []string{
		"",
		"not-a-hash",
		"$$$$$",
		"$argon2i$v=19$m=65536,t=1,p=4$AAAA$AAAA",
		"$argon2id$v=18$m=65536,t=1,p=4$AAAA$AAAA",
		"$argon2id$v=19$m=0,t=1,p=4$AAAA$AAAA",
		"$argon2id$v=19$m=65536,t=1,p=4$$AAAA",
		"$argon2id$v=19$m=65536,t=1,p=4$AAAA$",
	}

	for _, encoded := range cases {
		ok, err := ComparePassword(encoded, "any-password")
		if err == nil || ok {
			t.Fatalf("expected error for %q, got ok=%t err=%v", encoded, ok, err)
		}
	}
}

func TestGeneratePassword(t *testing.T) {
	t.Parallel()

	pass, err := GeneratePassword(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(pass) != 20 {
		t.Fatalf("expected length 20, got %d", len(pass))
	}

	for _, invalidLen := range []int{0, -1} {
		if _, err := GeneratePassword(invalidLen); err == nil {
			t.Fatalf("expected error for length %d", invalidLen)
		}
	}
}
