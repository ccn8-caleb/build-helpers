package secrets

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// The least a secret must have: this many characters, and this many left
// when what's easy to guess counts as one (see [effective]).
const (
	minLength    = 12
	minEffective = 8
)

// StrengthDocs is where the minimum is explained.
const StrengthDocs = "https://build-docs.concatn8.com/helpers/run/#weak-secrets"

// CheckStrength fails if a secret is clearly too weak to use, naming its
// variable, except for the variables in allowWeak. It doesn't say what's
// wrong with one: whoever reads the log would know what to guess. A pass
// doesn't mean a secret is strong, only that it isn't plainly weak.
//
// Each secret in a value is checked by itself, without the text around it, so
// a long URL doesn't make up for a short password. Every name in allowWeak
// must be a variable with a secret, so that a misspelled one is noticed.
func (s *Set) CheckStrength(allowWeak []string) error {
	for _, name := range allowWeak {
		if len(s.parts[name]) == 0 {
			return fmt.Errorf("there's no secret called %q to allow as weak", name)
		}
	}
	var weak []string
	for _, name := range s.Names {
		if !slices.Contains(allowWeak, name) && slices.ContainsFunc(s.parts[name], isWeak) {
			weak = append(weak, name)
		}
	}
	if len(weak) == 0 {
		return nil
	}
	return fmt.Errorf("below the minimum for a secret: %s; what that is: %s", strings.Join(weak, ", "), StrengthDocs)
}

// isWeak reports whether a secret is below the minimum.
func isWeak(secret string) bool {
	chars := []rune(strings.ToLower(strings.TrimSpace(secret)))
	return len(chars) < minLength || effective(chars) < minEffective
}

// effective is how many characters a secret (in lower case) has when a
// repeat of what came before counts as nothing, and a common word or a run
// such as 1234, cba or aaa counts as one. A random string keeps nearly all of
// its length.
func effective(chars []rune) int {
	chars = chars[:period(chars)]
	plain := make([]rune, len(chars)) // with p@ssw0rd as password
	for i, c := range chars {
		plain[i] = c
		if letter, ok := lookalikes[c]; ok {
			plain[i] = letter
		}
	}
	n := 0
	for i := 0; i < len(chars); n++ {
		i += max(sequence(chars[i:]), word(chars[i:]), word(plain[i:]), 1)
	}
	return n
}

// period is the length of the shortest start that chars repeats, at least
// twice, to its end: 3 for abcabcab. Without one, it's the whole length.
func period(chars []rune) int {
	// prefix[i] is the length of the longest proper prefix of chars[:i+1]
	// that it also ends with.
	prefix := make([]int, len(chars))
	for i, k := 1, 0; i < len(chars); i++ {
		for k > 0 && chars[i] != chars[k] {
			k = prefix[k-1]
		}
		if chars[i] == chars[k] {
			k++
		}
		prefix[i] = k
	}
	if n := len(chars); n > 0 && 2*(n-prefix[n-1]) <= n {
		return n - prefix[n-1]
	}
	return len(chars)
}

// sequence is the length of the run chars starts with, of letters or digits that
// go up, down or stay the same, or 0 if it's shorter than 3.
func sequence(chars []rune) int {
	if len(chars) < 3 {
		return 0
	}
	step := chars[1] - chars[0]
	if step < -1 || step > 1 {
		return 0
	}
	n := 1
	for n < len(chars) && chars[n]-chars[n-1] == step && (step == 0 || unicode.IsLetter(chars[n]) || unicode.IsDigit(chars[n])) {
		n++
	}
	if n < 3 {
		return 0
	}
	return n
}

// word is the length of the longest common word chars starts with, or 0.
func word(chars []rune) int {
	longest := 0
	for _, w := range commonWords {
		if len(w) > longest && len(w) <= len(chars) && string(chars[:len(w)]) == w {
			longest = len(w)
		}
	}
	return longest
}

// lookalikes are the characters people use in place of a letter.
var lookalikes = map[rune]rune{'@': 'a', '4': 'a', '3': 'e', '1': 'i', '0': 'o', '$': 's', '5': 's', '7': 't'}

// commonWords are what weak passwords and placeholders are made of, in
// lower case and ASCII.
var commonWords = strings.Fields(`
	password passwort passwd passphrase pass pwd secret secrets token apikey api key keys credential credentials
	changeme changeit change replaceme replace placeholder example sample dummy default insert enter your here
	todo fixme temp temporary none null undefined value string
	test tests testing tester demo dev develop development stage staging prod production local localhost
	admin administrator root user username guest login welcome hello letmein access master super server service
	database postgres postgresql mysql mariadb mongo mongodb redis rabbitmq oracle docker kubernetes vault openbao
	qwerty qwertz qwertyuiop azerty asdf asdfgh asdfghjkl zxcv zxcvbn zxcvbnm
	iloveyou monkey dragon sunshine princess football baseball shadow superman batman trustno foobar foo bar baz
`)
