package auth

import (
	"strings"
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	encoded, err := HashPassword("a correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected PHC hash: %s", encoded)
	}
	matched, err := VerifyPassword(encoded, "a correct horse battery")
	if err != nil || !matched {
		t.Fatalf("correct password = %v, %v", matched, err)
	}
	matched, err = VerifyPassword(encoded, "the wrong password")
	if err != nil || matched {
		t.Fatalf("wrong password = %v, %v", matched, err)
	}
}

func TestPasswordBoundsAndMalformedHash(t *testing.T) {
	if _, err := HashPassword("too-short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := HashPassword(strings.Repeat("x", 129)); err == nil {
		t.Fatal("long password accepted")
	}
	if _, err := VerifyPassword("not-phc", "password"); err == nil {
		t.Fatal("malformed hash accepted")
	}
}
