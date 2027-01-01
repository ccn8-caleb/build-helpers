package secrets

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

func TestReadMessages(t *testing.T) {
	file := filepath.Join(t.TempDir(), "known.txt")
	read := func(content string) ([]string, error) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return ReadMessages(file)
	}
	got, err := read("# errors\n  connection refused\r\n\nstep 1: é\nconnection refused\n")
	if err != nil || !reflect.DeepEqual(got, []string{"connection refused", "step 1: é"}) {
		t.Errorf("got %q, %v", got, err)
	}
	for content, want := range map[string]string{
		"connection refused\nééééé\n": "known.txt:2: a message needs at least 6 characters",
		"# nothing\n\n":               "has no messages",
	} {
		if _, err := read(content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", content, err, want)
		}
	}
	if _, err := ReadMessages(file + "x"); err == nil {
		t.Error("a missing file was read")
	}
}

func TestTellable(t *testing.T) {
	s, err := load(t, "A: ref+openbao://a#/b\nURL: pg://u:ref+openbao://a#/c+@host/x\nPEM: ref+openbao://a#/d\nLEVEL: warning\n",
		clitest.Reply{Stdout: `{"A":"Hunter2","URL":"pg://u:p4ss@host/x","PEM":"-----BEGIN-----\nabcdefghij\n","LEVEL":"warning"}`})
	if err != nil {
		t.Fatal(err)
	}
	// Left out: with a secret in it, or part of one, in any case, for a part
	// of a value and a line of one too. A plain setting isn't a secret.
	got := s.Tellable([]string{"connection refused", "is HUNTER2", "hunter", "with p4ss", "@host/x", "bcdefgh", "xabcdefghijx", "warning: slow"})
	if !reflect.DeepEqual(got, []string{"connection refused", "warning: slow"}) {
		t.Errorf("got %q", got)
	}
	if got := s.Tellable([]string{"hunter"}); got == nil || len(got) != 0 {
		t.Errorf("all left out: %#v, want an empty list", got)
	}
	if got := s.Tellable(nil); got != nil {
		t.Errorf("no list: %#v", got)
	}
}
