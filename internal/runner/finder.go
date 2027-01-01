package runner

import (
	"bytes"
	"io"
	"sync"
)

// finder looks for known messages in a command's output and keeps nothing
// else of it. It's how a command whose output is withheld can still say what
// went wrong: in words from a list, never the command's own.
type finder struct {
	messages []string
	longest  int

	mu    sync.Mutex // the output's two streams are written at the same time
	found []string   // in the order they first appeared
	seen  map[string]bool
}

// newFinder returns a finder for messages.
func newFinder(messages []string) *finder {
	f := &finder{messages: messages, seen: map[string]bool{}}
	for _, m := range messages {
		f.longest = max(f.longest, len(m))
	}
	return f
}

// stream returns a writer for one stream of the output.
func (f *finder) stream() io.Writer { return &finderStream{f: f} }

// finderStream is one stream: a message is found across two writes, but not
// half in stdout and half in stderr.
type finderStream struct {
	f   *finder
	end []byte // of what was written before: too short to hold a whole message
}

// Write looks for messages in p and the end of what came before it. It never
// fails.
func (s *finderStream) Write(p []byte) (int, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	text := append(s.end, p...)
	for {
		// The earliest new one first, so found is in order.
		first, at := "", -1
		for _, m := range s.f.messages {
			if s.f.seen[m] {
				continue
			}
			if i := bytes.Index(text, []byte(m)); i >= 0 && (at < 0 || i < at) {
				first, at = m, i
			}
		}
		if at < 0 {
			break
		}
		s.f.seen[first] = true
		s.f.found = append(s.f.found, first)
	}
	keep := min(len(text), max(s.f.longest-1, 0))
	s.end = append([]byte(nil), text[len(text)-keep:]...)
	return len(p), nil
}
