package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

func TestIsWeak(t *testing.T) {
	for _, secret := range []string{
		"", "94817", "q8VzTm3kYw6", "q8VzTm3kYw6   \n", // too short, and space doesn't help
		"password1234", "P@ssw0rd2027", "PASSWORDPASSWORD", "changeme-changeme", "changeme-prod-01", "admin123456789",
		"your-api-key-here", "<your-secret-token>", "${DB_PASSWORD}", "postgres-password", "test-test-test", "qwertyuiop12",
		"aaaaaaaaaaaaaaaaaaaa", "123456789012", "abcdefghijklmnop", "987654321098", "x7Gq!x7Gq!x7Gq!x7", "--------------------",
	} {
		if !isWeak(secret) {
			t.Errorf("%q passes", secret)
		}
	}
	for _, secret := range []string{
		"q8VzTm3kYw6r", "correct-horse-battery-staple", "key-839201847562", "ééàüöñçßøåæþ", "sk_test_9fK2mQ7xLw4Z",
		"550e8400-e29b-41d4-a716-446655440000", "Summer2027!Tokyo", // weak, but not plainly
	} {
		if isWeak(secret) {
			t.Errorf("%q is refused", secret)
		}
	}
}

// TestEffective has the examples in docs/helpers/run.md.
func TestEffective(t *testing.T) {
	for secret, want := range map[string]int{
		"password1234": 2, "p@ssw0rd": 1, "123456789012": 2, "x7gq!x7gq!x7gq!": 5, "q8vztm3kyw6r": 12, "": 0,
	} {
		if got := effective([]rune(secret)); got != want {
			t.Errorf("effective(%q) = %d, want %d", secret, got, want)
		}
	}
}

// TestRandomIsNeverWeak: what a generator makes must always pass.
func TestRandomIsNeverWeak(t *testing.T) {
	for range 2000 {
		b := make([]byte, 16)
		rand.Read(b)
		for _, secret := range []string{base64.StdEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b), hex.EncodeToString(b)} {
			if isWeak(secret) {
				t.Fatalf("%q is refused", secret)
			}
		}
	}
}

func TestCheckStrength(t *testing.T) {
	s, err := load(t, "URL: postgres://app:ref+openbao://a#/b+@db.example.com:5432/shop\nOK: ref+openbao://a#/c\nLEVEL: info\n",
		clitest.Reply{Stdout: `{"URL":"postgres://app:shortpw@db.example.com:5432/shop","OK":"q8VzTm3kYw6r","LEVEL":"info"}`})
	if err != nil {
		t.Fatal(err)
	}
	// The password is checked, not the long URL around it.
	err = s.CheckStrength(nil)
	if err == nil || err.Error() != "below the minimum for a secret: URL; what that is: "+StrengthDocs {
		t.Errorf("err = %v", err)
	}
	if err := s.CheckStrength([]string{"URL", "OK"}); err != nil {
		t.Errorf("allowed: %v", err)
	}
	for _, name := range []string{"LEVEL", "URl"} {
		if err := s.CheckStrength([]string{"URL", name}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("allowing %s: %v", name, err)
		}
	}
}
