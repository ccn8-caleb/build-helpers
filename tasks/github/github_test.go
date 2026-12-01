package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestFormatKV(t *testing.T) {
	if got := FormatKV("tag", "v1.2.3"); got != "tag=v1.2.3\n" {
		t.Errorf("single line: got %q", got)
	}
	got := FormatKV("notes", "line1\nline2")
	if !strings.HasPrefix(got, "notes<<ghadelimiter_") || !strings.Contains(got, "\nline1\nline2\n") {
		t.Errorf("multi line: got %q", got)
	}
}

func TestPRFromRef(t *testing.T) {
	cases := map[string]int{"refs/pull/42/merge": 42, "refs/heads/main": 0, "": 0}
	for ref, want := range cases {
		if got := prFromRef(ref); got != want {
			t.Errorf("prFromRef(%q) = %d, want %d", ref, got, want)
		}
	}
}

// fakeGitHub stores issue comments in memory.
type fakeGitHub struct {
	mu       sync.Mutex
	comments []issueComment
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var in struct{ Body string }
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/o/r/issues/7/comments"):
		json.NewEncoder(w).Encode(f.comments)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/7/comments":
		json.NewDecoder(r.Body).Decode(&in)
		c := issueComment{ID: int64(len(f.comments) + 1), Body: in.Body}
		c.HTMLURL = fmt.Sprintf("https://example/c/%d", c.ID)
		f.comments = append(f.comments, c)
		json.NewEncoder(w).Encode(c)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/o/r/issues/comments/"):
		json.NewDecoder(r.Body).Decode(&in)
		var id int64
		fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/repos/o/r/issues/comments/"), "%d", &id)
		f.comments[id-1].Body = in.Body
		json.NewEncoder(w).Encode(f.comments[id-1])
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func TestUpsertCommentSticky(t *testing.T) {
	fake := &fakeGitHub{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	c := &Client{API: srv.URL, Token: "t", HTTP: srv.Client()}
	ctx := context.Background()

	if _, err := c.UpsertComment(ctx, "o/r", 7, "unrelated", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpsertComment(ctx, "o/r", 7, "plan v1", "tf-plan"); err != nil {
		t.Fatal(err)
	}
	url, err := c.UpsertComment(ctx, "o/r", 7, "plan v2", "tf-plan")
	if err != nil {
		t.Fatal(err)
	}

	if len(fake.comments) != 2 {
		t.Fatalf("got %d comments, want 2 (sticky comment should be updated, not duplicated)", len(fake.comments))
	}
	if body := fake.comments[1].Body; !strings.Contains(body, "plan v2") || !strings.Contains(body, "ci-comment:tf-plan") {
		t.Errorf("sticky comment body = %q", body)
	}
	if url != "https://example/c/2" {
		t.Errorf("url = %q", url)
	}
}
