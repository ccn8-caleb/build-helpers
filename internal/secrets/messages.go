package secrets

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// minMessage is the shortest message a list may have, in characters. A list
// of single letters would tell which ones are in a secret.
const minMessage = 6

// ReadMessages reads a list of messages to look for in a command's output: one
// on each line, without the spaces around it. Empty lines and those that
// start with # are left out.
func ReadMessages(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var messages []string
	seen := map[string]bool{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || seen[line] {
			continue
		}
		if utf8.RuneCountInString(line) < minMessage {
			return nil, fmt.Errorf("%s:%d: a message needs at least %d characters", file, i+1, minMessage)
		}
		seen[line] = true
		messages = append(messages, line)
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("%s has no messages", file)
	}
	return messages, nil
}

// Tellable is the messages that bh may say were in the output. It leaves out
// one that has a secret in it, or is part of one, whatever the case: saying
// it was there could confirm a guess. Nothing says which were left out, as
// that would confirm it too; an empty list isn't nil, so the caller can say that
// none was found, as it would for any other.
func (s *Set) Tellable(messages []string) []string {
	if messages == nil {
		return nil
	}
	tell := []string{}
next:
	for _, message := range messages {
		m := strings.ToLower(message)
		for _, secret := range s.secrets {
			if strings.Contains(m, secret) || strings.Contains(secret, m) {
				continue next
			}
		}
		tell = append(tell, message)
	}
	return tell
}
