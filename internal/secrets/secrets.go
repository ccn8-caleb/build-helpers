// Package secrets reads a command's secrets with vals
// (https://github.com/helmfile/vals), for `bh run --vals` (decision 006).
//
// vals does the reading: its file maps variables to addresses in OpenBao,
// AWS, Azure and many more, and it signs in to each of them. [Load] runs
// `vals eval` on the file and returns the variables as a [Set], for a
// command's environment.
//
// Nothing here ever shows a secret, and that includes what vals prints: its
// errors can quote the start of one. So vals' output is never passed on, and
// every error is in this package's own words, with at most the names of
// variables, files and stores.
package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// ErrNotInstalled is [Load]'s error when there's no vals on PATH.
var ErrNotInstalled = fmt.Errorf("vals: %w; install it from https://github.com/helmfile/vals#installation", exec.ErrNotFound)

// Set is the variables of one vals file, read from their stores.
type Set struct {
	// Names are the variables, sorted.
	Names []string
	// Stores counts the variables read from each kind of store, by the
	// name vals gives it ("openbao", "awssecrets"). A variable with no
	// address in it isn't counted, as it isn't a secret.
	Stores map[string]int

	values  map[string]string
	parts   map[string][]string // each variable's secrets, without the text around them
	secrets []string            // in lower case: the values from stores, and their parts and lines
}

// Argv is the command [Load] runs to read file.
func Argv(file string) []string { return []string{"vals", "eval", "-f", file, "-o", "json"} }

// Load reads the vals file and every secret it names. It fails if one
// can't be read or is empty, or if a variable isn't a single value: a
// command shouldn't start with half its settings.
func Load(ctx context.Context, file string) (*Set, error) {
	raw, err := readFile(file)
	if err != nil {
		return nil, err
	}
	argv := Argv(file)
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil, ErrNotInstalled
	}
	out, messages, err := run(ctx, argv)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, explain(raw, file, messages)
	}
	var read map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber() // a number stays as it's written, not 1e+06
	if dec.Decode(&read) != nil {
		// Without the decoder's error, which can quote the input.
		return nil, errors.New("vals printed something that isn't JSON; is it a recent version?")
	}
	return newSet(raw, read)
}

// Version is the installed vals' version, such as "0.54.0", or "" if it
// doesn't say.
func Version(ctx context.Context) string {
	out, _, err := run(ctx, []string{"vals", "version"})
	if err != nil {
		return ""
	}
	if m := versionLine.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

// versionLine is the line of `vals version` that has the version.
var versionLine = regexp.MustCompile(`(?m)^Version:\s*(\S+)`)

// run runs vals and returns what it printed, and its messages apart, so that
// neither reaches the log.
func run(ctx context.Context, argv []string) (out []byte, messages string, err error) {
	var buf bytes.Buffer
	before := execx.Stderr
	execx.Stderr = &buf
	defer func() { execx.Stderr = before }()
	out, err = execx.Output(ctx, "", argv[0], argv[1:]...)
	return out, buf.String(), err
}

// reasons are what a failure to read a secret can be, found by what vals'
// message contains. The first that fits is given, in these words and never
// in vals' own.
var reasons = []struct {
	why  string
	find *regexp.Regexp
}{
	{"the store doesn't have it, or not under that key", regexp.MustCompile(`no value found for key|no secret found for path|NotFound|does not exist`)},
	{"the secret has no keys to take one from, so its address shouldn't end with #/key", regexp.MustCompile(`unmarshal errors|as yaml`)},
	{"the sign-in has expired, or isn't valid", regexp.MustCompile(`Expired|InvalidClientTokenId|UnrecognizedClient|InvalidSignature|AADSTS`)},
	{"permission denied to the KMS key the secret is encrypted with", regexp.MustCompile(`Access to KMS|kms:Decrypt`)},
	{"permission denied", regexp.MustCompile(`permission denied|AccessDenied|Forbidden|Code: 403`)},
	{"the job isn't signed in to the store", regexp.MustCompile(`isn't set|missing client token|get credentials|refresh cached credentials|IMDS|Credential: |az login`)},
	{"no AWS region is set", regexp.MustCompile(`Missing Region`)},
	{"the AWS profile doesn't exist", regexp.MustCompile(`failed to get shared config profile`)},
	{"couldn't reach the store", regexp.MustCompile(`connection refused|no such host|timeout|deadline exceeded|certificate`)},
}

// explain turns vals' messages into an error that holds none of them: which
// variable couldn't be read, from what kind of store, and why, as far as bh
// recognises it.
func explain(raw map[string]any, file, messages string) error {
	why := fmt.Sprintf("vals failed for a reason bh doesn't know. Its message isn't shown, as it can hold a secret; "+
		"to see it, run this where nobody else can: vals eval -f %s > /dev/null", file)
	for _, r := range reasons {
		if r.find.MatchString(messages) {
			why = r.why
			break
		}
	}
	var failed []string
	for name, v := range raw {
		template, _ := v.(string)
		for _, m := range address.FindAllStringSubmatch(template, -1) {
			if strings.Contains(messages, "expand "+m[3]+":") {
				failed = append(failed, fmt.Sprintf("%s (%s)", name, store(m[3])))
				break
			}
		}
	}
	if len(failed) == 0 {
		return errors.New(why)
	}
	sort.Strings(failed)
	return fmt.Errorf("%s: %s", strings.Join(failed, ", "), why)
}

// readFile reads a vals file as it is, addresses and all, and checks that
// it can be a command's environment. Someone may have put a secret in the
// file itself, so its errors don't quote it.
func readFile(file string) (map[string]any, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if yaml.Unmarshal(data, &raw) != nil {
		return nil, fmt.Errorf("%s isn't a vals file, which has a NAME: value on each line", file)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s has no variables", file)
	}
	for name := range raw {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return nil, fmt.Errorf("%s has a name that can't be a variable's: it's empty, or has a = in it", file)
		}
	}
	return raw, nil
}

// address is how vals finds an address in a value: its own pattern
// (expansion.DefaultRefRegexp), which ends at a space, a quote or a "+".
// The third group is the address, starting with the store.
var address = regexp.MustCompile(`((secret)?ref)\+([^\+:]*://[^\+\n ]+[^\+\n ",])\+?`)

// store is the kind of store an address is in: what's before its "://".
func store(address string) string {
	name, _, _ := strings.Cut(address, "://")
	return name
}

// newSet checks what vals read against the file.
func newSet(raw, read map[string]any) (*Set, error) {
	s := &Set{Stores: map[string]int{}, values: map[string]string{}, parts: map[string][]string{}}
	for name := range raw {
		s.Names = append(s.Names, name)
	}
	sort.Strings(s.Names)
	for _, name := range s.Names {
		value, err := text(read[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if strings.Contains(value, "\x00") {
			return nil, fmt.Errorf("%s: has a NUL byte, which a variable can't hold", name)
		}
		s.values[name] = value

		template, _ := raw[name].(string)
		addresses := address.FindAllStringSubmatch(template, -1)
		counted := map[string]bool{}
		for _, m := range addresses {
			from := store(m[3])
			if strings.Contains(value, m[1]+"+"+m[3]) {
				// vals leaves the address of a store it doesn't know as it is.
				return nil, fmt.Errorf("%s: vals doesn't know a store called %q", name, from)
			}
			if !counted[from] {
				counted[from] = true
				s.Stores[from]++
			}
		}
		if len(addresses) == 0 {
			continue
		}
		found := secretsIn(template, value)
		s.parts[name] = found
		for _, secret := range append(slices.Clone(found), value) {
			if secret == "" {
				return nil, fmt.Errorf("%s: the secret is empty", name)
			}
			for _, line := range append(strings.Split(secret, "\n"), secret) {
				if line = strings.TrimSpace(line); line != "" {
					s.secrets = append(s.secrets, strings.ToLower(line))
				}
			}
		}
	}
	return s, nil
}

// text is a value as an environment variable holds it. Anything but a
// single value is an error: an address that gives a whole secret needs to
// say which key of it.
func text(v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool:
		return fmt.Sprint(v), nil
	case nil:
		return "", errors.New("has no value")
	}
	return "", errors.New("isn't a single value (to take one key of a secret, end its address with #/key)")
}

// secretsIn is what each address in template became in value, found by the
// text around them: the password alone, for postgres://app:ref+…+@db. If
// value doesn't have that text, it's the whole value.
func secretsIn(template, value string) []string {
	var pattern strings.Builder
	pattern.WriteString(`(?s)^`)
	end := 0
	for _, m := range address.FindAllStringIndex(template, -1) {
		pattern.WriteString(regexp.QuoteMeta(template[end:m[0]]) + `(.*?)`)
		end = m[1]
	}
	pattern.WriteString(regexp.QuoteMeta(template[end:]) + `$`)
	re, err := regexp.Compile(pattern.String())
	if err != nil {
		return []string{value}
	}
	m := re.FindStringSubmatch(value)
	if m == nil {
		return []string{value}
	}
	return m[1:]
}

// Env is the variables as NAME=value, for a command's environment.
func (s *Set) Env() []string {
	env := make([]string, 0, len(s.Names))
	for _, name := range s.Names {
		env = append(env, name+"="+s.values[name])
	}
	return env
}

// Replaces lists the variables that lookup (os.LookupEnv) already has with
// another value, which the file's replaces.
func (s *Set) Replaces(lookup func(string) (string, bool)) []string {
	var names []string
	for _, name := range s.Names {
		if old, set := lookup(name); set && old != s.values[name] {
			names = append(names, name)
		}
	}
	return names
}
