package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	password := "correct horse battery staple"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}

	matched, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !matched {
		t.Fatal("expected password to match")
	}

	matched, err = VerifyPassword("incorrect password value", hash)
	if err != nil {
		t.Fatalf("VerifyPassword mismatch: %v", err)
	}
	if matched {
		t.Fatal("unexpected password match")
	}
}

func TestPasswordPolicyAndMalformedHash(t *testing.T) {
	if _, err := HashPassword("too-short"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("expected ErrInvalidPassword, got %v", err)
	}
	if matched, err := VerifyPassword("a valid password phrase", "not-a-phc-hash"); matched || !errors.Is(err, ErrInvalidHash) {
		t.Fatalf("expected ErrInvalidHash, got matched=%v err=%v", matched, err)
	}
}
