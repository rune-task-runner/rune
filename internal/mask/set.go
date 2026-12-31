package mask

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// Placeholder replaces every occurrence of a tracked secret value on every
	// output surface (contract §2.2).
	Placeholder = "***"
	// MinLen is the minimum tracked value (or value-line) length in bytes;
	// shorter values are never value-masked to avoid corrupting unrelated
	// output (FR-007).
	MinLen = 4
)

// namePatterns are the built-in sensitive-name patterns, matched
// case-insensitively as substrings of a variable NAME (contract §2.1).
var namePatterns = []string{
	"TOKEN", "SECRET", "PASSWORD", "PASSWD", "APIKEY", "API_KEY",
	"PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL", "AUTH",
}

// builtinUnmasked are ubiquitous, definitively non-secret variable names the
// AUTH pattern would otherwise capture — masking git author names, the
// ssh-agent socket path, or the X11 authority file path silently corrupts
// ordinary output (e.g. `git log` author columns, or a script echoing
// $XAUTHORITY for a container bind-mount). An explicit `set secrets`
// declaration still re-includes any of them; only the pattern rule is bypassed.
var builtinUnmasked = map[string]struct{}{
	"SSH_AUTH_SOCK":    {},
	"GIT_AUTHOR_NAME":  {},
	"GIT_AUTHOR_EMAIL": {},
	"GIT_AUTHOR_DATE":  {},
	"XAUTHORITY":       {},
}

// Set is a collection of secret values to mask. Only a set made by Growing
// changes after it was built. A Set is safe for concurrent use.
type Set struct {
	values  atomic.Pointer[values] // nil means none
	growing bool
	added   *Set       // only what Add got; nil unless growing
	addMu   sync.Mutex // serializes Add
}

// values is one immutable state of a Set.
type values struct {
	entries [][]byte  // unique, sorted longest-first (leftmost-longest matching)
	first   [256]bool // fast reject: bytes that can start an entry
}

// NewSet derives the secret-value set from KEY=value environment pairs.
// A variable is tracked when its name matches a built-in pattern and is not
// exempted, or when it is explicitly declared. Values are split per line;
// lines shorter than MinLen are dropped (data-model derivation steps 1–4).
func NewSet(env, declared, exempt []string) *Set {
	decl := toNameSet(declared)
	ex := toNameSet(exempt)
	s := &Set{}
	var lines [][]byte
	for _, pair := range env {
		eq := strings.IndexByte(pair, '=')
		if eq > 0 && isSecretName(pair[:eq], decl, ex) {
			lines = append(lines, Lines(pair[eq+1:])...)
		}
	}
	if len(lines) > 0 {
		s.values.Store(newValues(lines))
	}
	return s
}

// Lines returns the parts of a secret value that a Set tracks: its lines of
// MinLen bytes or more. A value with none cannot be masked.
func Lines(value string) [][]byte {
	var lines [][]byte
	for line := range strings.SplitSeq(value, "\n") {
		if line = strings.TrimSuffix(line, "\r"); len(line) >= MinLen {
			lines = append(lines, []byte(line))
		}
	}
	return lines
}

// newValues indexes entries, which it takes over. There is at least one.
func newValues(entries [][]byte) *values {
	slices.SortFunc(entries, func(a, b []byte) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return bytes.Compare(a, b)
	})
	v := &values{entries: slices.CompactFunc(entries, bytes.Equal)}
	for _, e := range v.entries {
		v.first[e[0]] = true
	}
	return v
}

// Growing returns a copy of s that Add extends, for a run that fetches
// secrets after its writers were made (spec 067). s may be nil. The copy is
// never Empty, so nothing that masks with it is skipped.
func (s *Set) Growing() *Set {
	g := &Set{growing: true, added: &Set{}}
	if s != nil {
		g.values.Store(s.values.Load())
		if s.added != nil {
			g.added.values.Store(s.added.values.Load())
		}
	}
	return g
}

// Add tracks secret values from now on, whatever their variables are called:
// no exemption applies to them. s must be a set made by Growing.
func (s *Set) Add(secrets ...string) {
	s.addMu.Lock()
	defer s.addMu.Unlock()
	s.extend(secrets)
	s.added.extend(secrets)
}

func (s *Set) extend(secrets []string) {
	var entries [][]byte
	if v := s.values.Load(); v != nil {
		entries = slices.Clone(v.entries)
	}
	for _, secret := range secrets {
		entries = append(entries, Lines(secret)...)
	}
	if len(entries) > 0 {
		s.values.Store(newValues(entries))
	}
}

// Empty reports whether the set tracks no values; callers skip wrapping
// writers entirely for an empty set (FR-008). A nil Set is empty.
func (s *Set) Empty() bool { return s == nil || (!s.growing && s.values.Load() == nil) }

// MaskString replaces every occurrence of every entry in one shot (no carry).
func (s *Set) MaskString(in string) string {
	out, _ := s.scan([]byte(in), true)
	return string(out)
}

// MaskAdded is MaskString for the values Add got, and no others: an agent's
// prompt may hold a secret its author wrote into it, but none a task fetched.
func (s *Set) MaskAdded(in string) string {
	if s == nil || s.added == nil {
		return in
	}
	return s.added.MaskString(in)
}

// scan masks buf, returning the emittable output and the retained tail: the
// leftmost suffix that is a proper prefix of some entry (nil when final is
// true — at end-of-stream an incomplete prefix is, by definition, not the
// secret, but completed entries within the tail are still masked).
func (s *Set) scan(buf []byte, final bool) (out, carry []byte) {
	v := s.values.Load()
	if v == nil {
		return buf, nil
	}
	// Fast path: a chunk containing no byte that can start an entry passes
	// through without allocating or copying.
	start := 0
	for start < len(buf) && !v.first[buf[start]] {
		start++
	}
	if start == len(buf) {
		return buf, nil
	}
	out = make([]byte, 0, len(buf))
	out = append(out, buf[:start]...)
	i := start
	for i < len(buf) {
		if !v.first[buf[i]] {
			j := i + 1
			for j < len(buf) && !v.first[buf[j]] {
				j++
			}
			out = append(out, buf[i:j]...)
			i = j
			continue
		}
		matched := false
		rest := buf[i:]
		// Entries are longest-first: a longer entry that might still complete
		// in the next chunk wins over a shorter full match; Flush re-scans the
		// carry in final mode, so a completed shorter secret can never leak.
		for _, e := range v.entries {
			if len(e) <= len(rest) {
				if bytes.Equal(rest[:len(e)], e) {
					out = append(out, Placeholder...)
					i += len(e)
					matched = true
					break
				}
			} else if !final && bytes.HasPrefix(e, rest) {
				return out, append([]byte(nil), rest...)
			}
		}
		if !matched {
			out = append(out, buf[i])
			i++
		}
	}
	return out, nil
}

// SecretName reports whether NewSet tracks the value of a variable named
// name: one declared, or one that matches a built-in pattern and is neither
// exempt nor one of the built-in exemptions. Names are compared ignoring
// case.
func SecretName(name string, declared, exempt []string) bool {
	return isSecretName(name, toNameSet(declared), toNameSet(exempt))
}

// isSecretName applies the name rules on the uppercased name, so declared and
// exempt lookups are case-insensitive exactly like the built-in patterns.
func isSecretName(name string, declared, exempt map[string]struct{}) bool {
	upper := strings.ToUpper(name)
	if _, ok := declared[upper]; ok {
		return true
	}
	if _, ok := exempt[upper]; ok {
		return false
	}
	if _, ok := builtinUnmasked[upper]; ok {
		return false
	}
	return SensitiveName(upper)
}

// SensitiveName reports whether name matches one of the built-in
// sensitive-name patterns, ignoring case. It is the pattern rule alone, for
// names that are not environment variables, such as task parameters: the
// environment's exemptions do not apply there.
func SensitiveName(name string) bool {
	upper := strings.ToUpper(name)
	for _, p := range namePatterns {
		if strings.Contains(upper, p) {
			return true
		}
	}
	return false
}

// toNameSet uppercases the names so lookups are case-insensitive.
func toNameSet(names []string) map[string]struct{} {
	if len(names) == 0 {
		return nil
	}
	m := make(map[string]struct{}, len(names))
	for _, n := range names {
		m[strings.ToUpper(n)] = struct{}{}
	}
	return m
}
