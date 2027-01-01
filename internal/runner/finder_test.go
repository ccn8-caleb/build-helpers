package runner

import (
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestFinder(t *testing.T) {
	messages := []string{"connection refused", "refused", "step 1", "step 10"}
	for _, c := range []struct {
		out  string
		want []string
	}{
		{"nothing here", nil},
		{"step 1 then connection refused, step 1 again", []string{"step 1", "connection refused", "refused"}},
		{"refused; step 10", []string{"refused", "step 1", "step 10"}},
		{"connection\nrefused", []string{"refused"}},
		{"Step 1", nil},
	} {
		// The same however the output is cut up, apart from the order of
		// messages that are inside each other.
		for _, size := range []int{1, 3, 7, 1000} {
			f := newFinder(messages)
			w := f.stream()
			for rest := c.out; rest != ""; {
				n := min(size, len(rest))
				io.WriteString(w, rest[:n])
				rest = rest[n:]
			}
			if !reflect.DeepEqual(f.found, c.want) {
				t.Errorf("%q in writes of %d: %q, want %q", c.out, size, f.found, c.want)
			}
		}
	}

	// Two streams are searched apart, and little of them is kept.
	f := newFinder(messages)
	a, b := f.stream(), f.stream()
	io.WriteString(a, "conn")
	io.WriteString(b, "ection refused"[:10])
	io.WriteString(a, strings.Repeat("x", 1000))
	if f.found != nil {
		t.Errorf("found %q across streams", f.found)
	}
	if n := len(a.(*finderStream).end); n != len("connection refused")-1 {
		t.Errorf("kept %d bytes", n)
	}
}
