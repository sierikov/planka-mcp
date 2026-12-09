package service

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf16"
)

// normalize is the form names are compared in: trimmed and lower-cased.
func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// jsLen is the length Planka checks a text's limit against: JavaScript's
// length, in UTF-16 code units, so an emoji counts two.
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// exactMatches returns the indexes of the names that are query, case and
// surrounding space ignored. An empty query matches nothing.
func exactMatches(query string, names []string) []int {
	q := normalize(query)
	if q == "" {
		return nil
	}
	var found []int
	for i, n := range names {
		if normalize(n) == q {
			found = append(found, i)
		}
	}
	return found
}

// findMatches returns the indexes of the names that match query: the exact
// matches when there are any, otherwise the prefix matches. An empty query
// matches nothing.
func findMatches(query string, names []string) []int {
	if found := exactMatches(query, names); len(found) > 0 {
		return found
	}
	q := normalize(query)
	if q == "" {
		return nil
	}
	var found []int
	for i, n := range names {
		if strings.HasPrefix(normalize(n), q) {
			found = append(found, i)
		}
	}
	return found
}

// matchName finds the one item ref names: the item whose ID it is, or else the
// one whose name matches, case and surrounding space ignored, an exact match
// beating a prefix. No match is an UnknownNameError that lists every name,
// several equal matches an AmbiguousError. scope says where the items live,
// for example `board "X"`. id, when not nil, gives each candidate of an
// AmbiguousError its ID, so the caller can retry with it.
func matchName[T any](kind, ref, scope string, items []T, name, id func(T) string) (T, error) {
	return pickName(kind, ref, scope, items, name, id, findMatches)
}

// exactName is matchName without prefixes: only a whole name matches. Writes
// use it, so that a short name never picks the wrong thing to change, and a
// name that is not there can be told apart and created.
func exactName[T any](kind, ref, scope string, items []T, name, id func(T) string) (T, error) {
	return pickName(kind, ref, scope, items, name, id, exactMatches)
}

// pickName is matchName and exactName, with the name matching given as match.
func pickName[T any](kind, ref, scope string, items []T, name, id func(T) string, match func(string, []string) []int) (T, error) {
	var zero T
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return zero, fmt.Errorf("%s is empty: give its name or ID", kind)
	}
	if id != nil {
		if it, ok := byID(ref, items, id); ok {
			return it, nil
		}
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = name(it)
	}
	found := match(ref, names)
	switch len(found) {
	case 0:
		return zero, &UnknownNameError{Kind: kind, Name: ref, Scope: scope, Valid: names}
	case 1:
		return items[found[0]], nil
	}
	cands := make([]Candidate, len(found))
	for i, idx := range found {
		cands[i] = Candidate{Label: names[idx]}
		if id != nil {
			cands[i].ID = id(items[idx])
		}
	}
	return zero, &AmbiguousError{Kind: kind, Query: ref, Candidates: cands}
}

// uniqueName refuses name when an item other than skip, the one being renamed,
// already has it, case and surrounding space ignored: two of one name would
// make every later reference to them ambiguous. scope says where, for example
// `board "X"`; it is empty for projects, which are Planka-wide.
func uniqueName[T any](kind, name, scope string, items []T, itemName, id func(T) string, skip string) error {
	for _, it := range items {
		if id(it) == skip || normalize(itemName(it)) != normalize(name) {
			continue
		}
		if scope == "" {
			return fmt.Errorf("a %s %q (id %s) already exists: pick another name", kind, itemName(it), id(it))
		}
		return fmt.Errorf("%s already has a %s %q (id %s): pick another name", scope, kind, itemName(it), id(it))
	}
	return nil
}

// byID finds the item whose ID is ref. Only a purely numeric ref, as Planka's
// IDs are, can match; it then wins over any name.
func byID[T any](ref string, items []T, id func(T) string) (T, bool) {
	ref = strings.TrimSpace(ref)
	if isDigits(ref) {
		for _, it := range items {
			if id(it) == ref {
				return it, true
			}
		}
	}
	var zero T
	return zero, false
}

// parseRef reads a Planka ID, or a Planka URL of the given kind ("cards" or
// "boards"), out of s. It reports false for anything else, such as a name.
func parseRef(s, kind string) (string, bool) {
	s = strings.TrimSpace(s)
	if isDigits(s) {
		return s, true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	segs := strings.Split(u.Path, "/")
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == kind && isDigits(segs[i+1]) {
			return segs[i+1], true
		}
	}
	return "", false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
