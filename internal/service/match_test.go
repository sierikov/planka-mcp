package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchName(t *testing.T) {
	ident := func(s string) string { return s }

	tests := []struct {
		name    string
		query   string
		items   []string
		want    string
		wantErr any
	}{
		{name: "exact beats prefix", query: "bug", items: []string{"bugfix", "bug"}, want: "bug"},
		{name: "case and whitespace are ignored", query: "  IN PROGRESS ", items: []string{"Open", "In progress"}, want: "In progress"},
		{name: "unique prefix wins", query: "ready", items: []string{"Open", "Ready for release"}, want: "Ready for release"},
		{name: "two exact matches are ambiguous", query: "done", items: []string{"Done", "Open", "DONE"}, wantErr: &AmbiguousError{}},
		{name: "two prefix matches are ambiguous", query: "bug", items: []string{"bugfix", "bugs"}, wantErr: &AmbiguousError{}},
		{name: "a miss is an unknown name", query: "Doing", items: []string{"Open", "Done"}, wantErr: &UnknownNameError{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := matchName("list", tc.query, `board "B"`, tc.items, ident, nil)
			switch tc.wantErr.(type) {
			case nil:
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			case *AmbiguousError:
				var amb *AmbiguousError
				require.ErrorAs(t, err, &amb)
				assert.Equal(t, "list", amb.Kind)
				assert.Equal(t, tc.query, amb.Query)
				assert.GreaterOrEqual(t, len(amb.Candidates), 2)
			case *UnknownNameError:
				var unk *UnknownNameError
				require.ErrorAs(t, err, &unk)
				assert.Equal(t, tc.items, unk.Valid, "Valid keeps board order")
				assert.Equal(t, `board "B"`, unk.Scope)
			}
		})
	}
}

func TestMatchNameRefusesAnEmptyQuery(t *testing.T) {
	_, err := matchName("list", "  ", `board "B"`, []string{"Open"}, func(s string) string { return s }, nil)

	require.EqualError(t, err, "list is empty: give its name or ID")
}

type named struct{ id, name string }

func namedName(n named) string { return n.name }
func namedID(n named) string   { return n.id }

func TestExactNameTakesWholeNamesAndIDs(t *testing.T) {
	items := []named{{"11", "Ready for release"}, {"12", "2026"}}

	_, err := exactName("list", "ready", "", items, namedName, namedID)
	var unk *UnknownNameError
	require.ErrorAs(t, err, &unk, "a prefix is no match")

	got, err := exactName("list", " 11 ", "", items, namedName, namedID)
	require.NoError(t, err)
	assert.Equal(t, "Ready for release", got.name, "an ID wins")

	got, err = exactName("list", "2026", "", items, namedName, namedID)
	require.NoError(t, err)
	assert.Equal(t, "12", got.id, "a number that is no ID is still a name")
}

func TestUniqueName(t *testing.T) {
	items := []named{{"1", "Done"}, {"2", "Open"}}

	require.NoError(t, uniqueName("list", " done ", `board "B"`, items, namedName, namedID, "1"), "an item keeps its own name")
	require.NoError(t, uniqueName("list", "Doing", `board "B"`, items, namedName, namedID, ""))
	require.EqualError(t, uniqueName("list", " DONE", `board "B"`, items, namedName, namedID, ""),
		`board "B" already has a list "Done" (id 1): pick another name`)
	require.EqualError(t, uniqueName("project", "open", "", items, namedName, namedID, ""),
		`a project "Open" (id 2) already exists: pick another name`)
}

func TestMatchNameCandidatesCarryIDs(t *testing.T) {
	type rec struct{ id, name string }
	items := []rec{{"1", "Done"}, {"2", "Open"}, {"3", "done"}}

	_, err := matchName("list", "done", "", items, func(r rec) string { return r.name }, func(r rec) string { return r.id })

	var amb *AmbiguousError
	require.ErrorAs(t, err, &amb)
	assert.Equal(t, []Candidate{{ID: "1", Label: "Done"}, {ID: "3", Label: "done"}}, amb.Candidates)
	assert.Equal(t, `"done" matches several lists: Done (id 1); done (id 3); retry with the id of the one you mean`, amb.Error())
}

func TestErrorStrings(t *testing.T) {
	unk := &UnknownNameError{
		Kind: "list", Name: "Doing", Scope: `board "Planka MCP"`,
		Valid: []string{"Open", "In progress", "Ready for release", "Done", "Dropped"},
	}
	assert.Equal(t,
		`no list "Doing" on board "Planka MCP"; valid lists: Open, In progress, Ready for release, Done, Dropped`,
		unk.Error())

	amb := &AmbiguousError{Kind: "board", Query: "Inbox", Candidates: []Candidate{
		{ID: "1", Label: "Personal / Inbox"}, {ID: "2", Label: "Work / Inbox"},
	}}
	assert.Equal(t, `"Inbox" matches several boards: Personal / Inbox (id 1); Work / Inbox (id 2); retry with the id of the one you mean`, amb.Error())

	assert.Equal(t, `"Done" matches several lists: Done; DONE; retry with one of them`,
		(&AmbiguousError{Kind: "list", Query: "Done", Candidates: []Candidate{{Label: "Done"}, {Label: "DONE"}}}).Error())

	assert.Equal(t, `no card matching "x" on board "B"; every word must be in the title or in the description: try fewer or other words; `+
		`archived cards were not searched: find one with search_cards include_archived=true, then use its id`,
		(&NoMatchError{Kind: "card", Query: "x", Scope: `board "B"`, ArchiveHint: true}).Error())
	assert.Equal(t, `no card matching "x"; every word must be in the title or in the description: try fewer or other words`,
		(&NoMatchError{Kind: "card", Query: "x"}).Error())
}

func TestParseRef(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		kind   string
		wantID string
		wantOK bool
	}{
		{name: "numeric id", in: "1234567890123456789", kind: "cards", wantID: "1234567890123456789", wantOK: true},
		{name: "id with spaces", in: " 42 ", kind: "cards", wantID: "42", wantOK: true},
		{name: "card url", in: "https://planka.example.com/cards/123?x=1", kind: "cards", wantID: "123", wantOK: true},
		{name: "board url", in: "https://planka.example.com/boards/77", kind: "boards", wantID: "77", wantOK: true},
		{name: "board url asked as card", in: "https://planka.example.com/boards/77", kind: "cards"},
		{name: "plain text", in: "backup script", kind: "cards"},
		{name: "url without id", in: "https://planka.example.com/cards/abc", kind: "cards"},
		{name: "empty", in: "", kind: "cards"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, ok := parseRef(tc.in, tc.kind)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantID, id)
		})
	}
}
