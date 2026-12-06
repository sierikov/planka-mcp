package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sierikov/planka-mcp/internal/planka"
)

const (
	// maxFieldName is the longest name Planka stores for a custom field or a
	// group of them, in UTF-16 units.
	maxFieldName = 128
	// maxGroupPlaces is how many groups made from a project group an error or
	// a result names; the rest are counted.
	maxGroupPlaces = 5
)

// Where a group of custom fields is.
const (
	placeProject = "project"
	placeBoard   = "board"
	placeCard    = "card"
)

// FieldGroups creates, changes and deletes groups of custom fields and their
// fields: a project's groups, a board's and a card's own. Setting a card's
// values is (*CustomFields).Set; (*Catalog).GetBoard and (*Cards).Get show
// the groups.
type FieldGroups struct {
	cards *Cards
	api   FieldGroupsAPI
}

// NewFieldGroups returns a FieldGroups service. It finds projects, boards and
// cards and holds the boards' write locks through cards, and writes through
// api.
func NewFieldGroups(cards *Cards, api FieldGroupsAPI) *FieldGroups {
	return &FieldGroups{cards: cards, api: api}
}

// GroupPlace says where a group of custom fields is. With Card set it is one
// of the card's own groups, and Board, if set, narrows the card's title
// search. With only Board set it is one of the board's groups, whose fields
// every card of the board has. With Project set it is one of the project's
// groups, which the groups of its boards and cards can be made from.
type GroupPlace struct {
	Project, Board, Card string
}

// NewField is a field to add to a group.
type NewField struct {
	Name              string
	ShowOnFrontOfCard bool
}

// CreateFieldGroup describes a new group at Where. From names one of the
// project's groups (by name or ID) to make a board's or a card's group from:
// the new group then has that group's fields, and its name unless Name is
// given. Place puts a board's or a card's group after or before another of
// the same place; with both empty it goes last.
type CreateFieldGroup struct {
	Where  GroupPlace
	Name   string
	From   string
	Fields []NewField
	Place  ListPlace
}

// FieldChange changes the field Field (exact name or ID) of a group. A nil
// field and an empty Place are left alone.
type FieldChange struct {
	Field             string
	Name              *string
	ShowOnFrontOfCard *bool
	Place             ListPlace
}

// UpdateFieldGroup changes the group Group (exact name or ID) at Where: its
// name, its place, its fields, and new fields at its end. A nil Name and an
// empty Place are left alone.
type UpdateFieldGroup struct {
	Where     GroupPlace
	Group     string
	Name      *string
	Place     ListPlace
	Fields    []FieldChange
	AddFields []NewField
}

// DeleteFieldGroup deletes the group Group (exact name or ID) at Where, or,
// with Fields, only those fields of it. What is filled in on cards goes too,
// so a delete that would take values, or groups made from a project group,
// is refused unless WithValues is set.
type DeleteFieldGroup struct {
	Where      GroupPlace
	Group      string
	Fields     []string
	WithValues bool
}

// FieldGroupResult is a group after a write. On says where it is; From names
// the project group it is made from, if any.
type FieldGroupResult struct {
	ID, Name, On, From string
	Fields             []FieldInfo
}

// FieldInfo is a field of a group.
type FieldInfo struct {
	Name              string
	ShowOnFrontOfCard bool
}

// DeletedFieldGroup is what a delete took away: the whole group (Group is
// true) or only its fields Fields, and the values they held on the cards in
// the boards' lists. Groups names the groups made from a deleted project
// group, at most maxGroupPlaces; MoreGroups counts the rest.
type DeletedFieldGroup struct {
	ID, Name, On string
	Group        bool
	Fields       []string
	Groups       []string
	MoreGroups   int
	Values       int
}

// FieldGroupSummary is a group as get_board lists it: its name, the project
// group it is made from, and its fields' names in order.
type FieldGroupSummary struct {
	Name, From string
	Fields     []string
}

// fieldGroup is a group of custom fields wherever it lives, with its fields
// in order. A board's or a card's group made from a project group has from
// set and that group's fields; its name is its own, or else the project
// group's.
type fieldGroup struct {
	id, name string
	position float64
	from     *planka.BaseCustomFieldGroup
	fields   []planka.CustomField
}

// groupPlace is the place of a group write, read under the board's lock when
// it is a board or a card. groups are the place's own groups, in order.
type groupPlace struct {
	kind     string
	scope    string
	project  planka.Project
	projects *planka.ProjectsResponse
	snap     *boardSnapshot       // a board or a card
	card     *planka.CardResponse // a card
	groups   []fieldGroup
	unlock   func()
}

// Create adds a group with its fields. Its name must differ from the other
// groups of the place, and for a card's group from its board's groups too,
// case ignored. A group made from a project group takes that group's fields,
// so it is given none of its own.
func (s *FieldGroups) Create(ctx context.Context, in CreateFieldGroup) (*FieldGroupResult, error) {
	name, from, fields, err := checkCreate(in)
	if err != nil {
		return nil, err
	}
	pl, err := s.load(ctx, in.Where)
	if err != nil {
		return nil, err
	}
	defer pl.unlock()
	if pl.kind == placeProject {
		return s.createProjectGroup(ctx, pl, name, from, in.Place, fields)
	}
	return s.createPlaceGroup(ctx, pl, name, from, in.Place, fields)
}

// checkCreate checks a new group before anything is read, and returns its
// name, the project group to make it from, and its fields, trimmed.
func checkCreate(in CreateFieldGroup) (name, from string, fields []NewField, err error) {
	name, from = strings.TrimSpace(in.Name), strings.TrimSpace(in.From)
	switch {
	case name == "" && from == "":
		return "", "", nil, errors.New("give the group a name, or from: a project group to make it from")
	case from != "" && len(in.Fields) > 0:
		return "", "", nil, errors.New("a group made from a project group has that group's fields: leave fields out, " +
			"or add them to the project group with update_custom_field_group")
	}
	if name != "" {
		if _, err := checkFieldName("custom field group", name); err != nil {
			return "", "", nil, err
		}
	}
	fields, err = checkNewFields(in.Fields, nil)
	return name, from, fields, err
}

// createPlaceGroup adds a group with its fields to the board or the card of
// pl, made from the project group from when it is not empty.
func (s *FieldGroups) createPlaceGroup(ctx context.Context, pl *groupPlace, name, from string, place ListPlace, fields []NewField) (*FieldGroupResult, error) {
	req := planka.CreateCustomFieldGroupRequest{}
	g := fieldGroup{name: name}
	if from != "" {
		base, err := pl.projectGroup(from)
		if err != nil {
			return nil, err
		}
		req.BaseCustomFieldGroupID = &base.id
		g.from = &planka.BaseCustomFieldGroup{ID: base.id, ProjectID: pl.project.ID, Name: base.name}
		g.fields = base.fields
		g.name = cmp.Or(name, base.name)
	}
	if name != "" {
		req.Name = &name
	}
	if err := pl.uniqueGroupName(g.name, ""); err != nil {
		return nil, err
	}
	var err error
	if req.Position, err = pl.groupPosition(place, ""); err != nil {
		return nil, err
	}
	var created *planka.CustomFieldGroup
	if pl.kind == placeBoard {
		created, err = s.api.CreateBoardCustomFieldGroup(ctx, pl.snap.resp.Item.ID, req)
	} else {
		created, err = s.api.CreateCardCustomFieldGroup(ctx, pl.card.Item.ID, req)
	}
	if err != nil {
		return nil, pl.rights(err, "")
	}
	g.id = created.ID
	if g.fields, err = s.addFields(ctx, pl, g, fields); err != nil {
		return nil, fmt.Errorf("custom field group %q (id %s) was created on %s, but %w", g.name, g.id, pl.scope, err)
	}
	return pl.result(g), nil
}

// createProjectGroup adds a group with its fields to the project of pl.
func (s *FieldGroups) createProjectGroup(ctx context.Context, pl *groupPlace, name, from string, place ListPlace, fields []NewField) (*FieldGroupResult, error) {
	if from != "" {
		return nil, errors.New("from is for a board's or a card's group: a project group is not made from another")
	}
	if _, err := pl.groupPosition(place, ""); err != nil {
		return nil, err
	}
	if err := pl.uniqueGroupName(name, ""); err != nil {
		return nil, err
	}
	created, err := s.api.CreateBaseCustomFieldGroup(ctx, pl.project.ID, name)
	if err != nil {
		return nil, pl.rights(err, "")
	}
	g := fieldGroup{id: created.ID, name: created.Name}
	if g.fields, err = s.addFields(ctx, pl, g, fields); err != nil {
		return nil, fmt.Errorf("custom field group %q (id %s) was created on %s, but %w", g.name, g.id, pl.scope, err)
	}
	return pl.result(g), nil
}

// Update renames or moves a group, changes its fields and adds new ones at
// its end. Everything is checked before the first write. The fields of a
// group made from a project group are that group's, so they are changed
// there.
func (s *FieldGroups) Update(ctx context.Context, in UpdateFieldGroup) (*FieldGroupResult, error) {
	name, err := checkUpdate(in)
	if err != nil {
		return nil, err
	}
	pl, err := s.load(ctx, in.Where)
	if err != nil {
		return nil, err
	}
	defer pl.unlock()
	g, err := pl.find(in.Group)
	if err != nil {
		return nil, err
	}
	if g.from != nil && (len(in.Fields) > 0 || len(in.AddFields) > 0) {
		return nil, fmt.Errorf("the fields of group %q are those of project group %q, and change there for every group made from it: "+
			"change them with project=%q group=%q", g.name, g.from.Name, pl.project.Name, g.from.Name)
	}
	patch, err := pl.groupPatch(g, name, in.Place)
	if err != nil {
		return nil, err
	}
	edits, fields, err := planFieldEdits(g, in.Fields, pl.scope)
	if err != nil {
		return nil, err
	}
	add, err := checkNewFields(in.AddFields, fields)
	if err != nil {
		return nil, err
	}
	return s.applyUpdate(ctx, pl, g, patch, edits, add)
}

// checkUpdate checks an update before anything is read, and returns the
// group's new name, trimmed, or nil.
func checkUpdate(in UpdateFieldGroup) (*string, error) {
	if in.Name == nil && in.Place == (ListPlace{}) && len(in.Fields) == 0 && len(in.AddFields) == 0 {
		return nil, errors.New("nothing to change: give name, after, before, fields or add_fields")
	}
	for _, c := range in.Fields {
		if c.Name == nil && c.ShowOnFrontOfCard == nil && c.Place == (ListPlace{}) {
			return nil, fmt.Errorf("nothing to change for field %q: give name, show_on_front_of_card, after or before", c.Field)
		}
		if c.Name != nil {
			if _, err := checkFieldName("custom field", *c.Name); err != nil {
				return nil, err
			}
		}
	}
	if _, err := checkNewFields(in.AddFields, nil); err != nil {
		return nil, err
	}
	if in.Name == nil {
		return nil, nil
	}
	name, err := checkFieldName("custom field group", *in.Name)
	return &name, err
}

// fieldEdit is a planned change of one field.
type fieldEdit struct {
	id, name string // name as the change gave it, for errors
	patch    planka.UpdateCustomFieldRequest
}

// applyUpdate sends a planned update: the group's own change, the field
// edits, then the new fields. A failure names what was already done.
func (s *FieldGroups) applyUpdate(ctx context.Context, pl *groupPlace, g fieldGroup, patch planka.UpdateCustomFieldGroupRequest,
	edits []fieldEdit, add []NewField,
) (*FieldGroupResult, error) {
	var done []string
	fail := func(err error) error {
		if len(done) == 0 {
			return err
		}
		return fmt.Errorf("%s already done, but %w", strings.Join(done, ", "), err)
	}
	if patch != (planka.UpdateCustomFieldGroupRequest{}) {
		if pl.kind == placeProject {
			updated, err := s.api.UpdateBaseCustomFieldGroup(ctx, g.id, patch.Name.Value)
			if err != nil {
				return nil, pl.rights(err, g.id)
			}
			g.name = updated.Name
		} else {
			updated, err := s.api.UpdateCustomFieldGroup(ctx, g.id, patch)
			if err != nil {
				return nil, pl.rights(err, g.id)
			}
			if n := deref(updated.Name); n != "" {
				g.name = n
			}
		}
		done = append(done, fmt.Sprintf("changing group %q", g.name))
	}
	for _, e := range edits {
		updated, err := s.api.UpdateCustomField(ctx, e.id, e.patch)
		if err != nil {
			return nil, fail(fmt.Errorf("changing field %q failed: %w", e.name, pl.rights(err, e.id)))
		}
		if i := slices.IndexFunc(g.fields, func(f planka.CustomField) bool { return f.ID == e.id }); i >= 0 {
			g.fields[i] = *updated
		}
		done = append(done, fmt.Sprintf("changing field %q", e.name))
	}
	sortCustomFields(g.fields)
	var err error
	if g.fields, err = s.addFields(ctx, pl, g, add); err != nil {
		return nil, fail(err)
	}
	return pl.result(g), nil
}

// Delete deletes a group, or only some of its fields. Planka deletes their
// values with them, and with a project group every group made from it, and
// keeps no copy; so a delete that takes any of that is refused unless
// WithValues is set. Values on archived cards are not counted, and go too.
func (s *FieldGroups) Delete(ctx context.Context, in DeleteFieldGroup) (*DeletedFieldGroup, error) {
	pl, err := s.load(ctx, in.Where)
	if err != nil {
		return nil, err
	}
	defer pl.unlock()
	g, err := pl.find(in.Group)
	if err != nil {
		return nil, err
	}
	if len(in.Fields) > 0 {
		return s.deleteFields(ctx, pl, g, in.Fields, in.WithValues)
	}
	out := &DeletedFieldGroup{ID: g.id, Name: g.name, On: pl.scope, Group: true, Fields: fieldNames(g.fields)}
	if pl.kind == placeProject {
		places, values, err := s.madeFrom(ctx, pl, g.id, nil)
		if err != nil {
			return nil, err
		}
		out.Values, out.Groups, out.MoreGroups = values, cutPlaces(places), max(0, len(places)-maxGroupPlaces)
		if len(places) > 0 && !in.WithValues {
			held := ""
			if values > 0 {
				held = ", which hold " + plural(values, "value")
			}
			return nil, fmt.Errorf("project group %q is used by %s%s; deleting it deletes them too, for good: "+
				"set with_values=true to delete it anyway", g.name, groupList(places), held)
		}
		if err := s.api.DeleteBaseCustomFieldGroup(ctx, g.id); err != nil {
			return nil, pl.rights(err, g.id)
		}
		return out, nil
	}
	out.Values = pl.values(g.id, nil)
	if out.Values > 0 && !in.WithValues {
		return nil, fmt.Errorf("custom field group %q holds %s on %s, and deleting it deletes them too, for good: "+
			"set with_values=true to delete it anyway", g.name, plural(out.Values, "value"), pl.cards())
	}
	if err := s.api.DeleteCustomFieldGroup(ctx, g.id); err != nil {
		return nil, pl.rights(err, g.id)
	}
	return out, nil
}

// deleteFields deletes the fields refs of the group g.
func (s *FieldGroups) deleteFields(ctx context.Context, pl *groupPlace, g fieldGroup, refs []string, withValues bool) (*DeletedFieldGroup, error) {
	if g.from != nil {
		return nil, fmt.Errorf("the fields of group %q are those of project group %q, and a field deleted there goes from every group made from it: "+
			"delete it with project=%q group=%q", g.name, g.from.Name, pl.project.Name, g.from.Name)
	}
	var gone []planka.CustomField
	var ids []string
	for _, ref := range refs {
		f, err := findField(g, ref, pl.scope)
		if err != nil {
			return nil, err
		}
		if slices.Contains(ids, f.ID) {
			return nil, fmt.Errorf("field %q is given twice", f.Name)
		}
		gone, ids = append(gone, f), append(ids, f.ID)
	}
	out := &DeletedFieldGroup{ID: g.id, Name: g.name, On: pl.scope, Fields: fieldNames(gone)}
	var where string
	if pl.kind == placeProject {
		places, values, err := s.madeFrom(ctx, pl, g.id, ids)
		if err != nil {
			return nil, err
		}
		out.Values, where = values, "the "+groupList(places)+" made from it"
	} else {
		out.Values, where = pl.values(g.id, ids), pl.cards()
	}
	if out.Values > 0 && !withValues {
		return nil, fmt.Errorf("those fields of group %q hold %s on %s, and deleting them deletes those too, for good: "+
			"set with_values=true to delete them anyway", g.name, plural(out.Values, "value"), where)
	}
	var done []string
	for _, f := range gone {
		if err := s.api.DeleteCustomField(ctx, f.ID); err != nil {
			err = pl.rights(err, f.ID)
			if len(done) > 0 {
				return nil, fmt.Errorf("fields %s were deleted, but deleting %q failed: %w", quoteAll(done), f.Name, err)
			}
			return nil, err
		}
		done = append(done, f.Name)
	}
	return out, nil
}

// planFieldEdits plans changes of g's fields, in order, each against the
// fields as the ones before it leave them, and returns the fields after.
// A new name must differ from the group's other fields, case ignored.
func planFieldEdits(g fieldGroup, changes []FieldChange, scope string) ([]fieldEdit, []planka.CustomField, error) {
	fields := slices.Clone(g.fields)
	var edits []fieldEdit
	for _, c := range changes {
		cur := fieldGroup{name: g.name, fields: fields}
		f, err := findField(cur, c.Field, scope)
		if err != nil {
			return nil, nil, err
		}
		var patch planka.UpdateCustomFieldRequest
		if c.Name != nil {
			if name := strings.TrimSpace(*c.Name); name != f.Name {
				if i := slices.IndexFunc(fields, func(o planka.CustomField) bool { return o.ID != f.ID && normalize(o.Name) == normalize(name) }); i >= 0 {
					return nil, nil, fmt.Errorf("group %q already has a field %q (id %s): pick another name", g.name, fields[i].Name, fields[i].ID)
				}
				patch.Name, f.Name = planka.Some(name), name
			}
		}
		if c.ShowOnFrontOfCard != nil && *c.ShowOnFrontOfCard != f.ShowOnFrontOfCard {
			patch.ShowOnFrontOfCard, f.ShowOnFrontOfCard = planka.Some(*c.ShowOnFrontOfCard), *c.ShowOnFrontOfCard
		}
		if c.Place != (ListPlace{}) {
			pos, err := fieldPosition(cur, c.Place, f.ID, scope)
			if err != nil {
				return nil, nil, err
			}
			patch.Position, f.Position = planka.Some(pos), pos
		}
		if patch == (planka.UpdateCustomFieldRequest{}) {
			continue
		}
		edits = append(edits, fieldEdit{id: f.ID, name: strings.TrimSpace(c.Field), patch: patch})
		fields[slices.IndexFunc(fields, func(o planka.CustomField) bool { return o.ID == f.ID })] = f
		sortCustomFields(fields)
	}
	return edits, fields, nil
}

// findField finds a field of g by ID, or by its exact name, case and
// surrounding space ignored.
func findField(g fieldGroup, ref, scope string) (planka.CustomField, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return planka.CustomField{}, errors.New("field is empty: give its name or ID")
	}
	if f, ok := byID(ref, g.fields, func(f planka.CustomField) string { return f.ID }); ok {
		return f, nil
	}
	var found []planka.CustomField
	for _, f := range g.fields {
		if normalize(f.Name) == normalize(ref) {
			found = append(found, f)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return planka.CustomField{}, &UnknownNameError{
			Kind: "custom field", Name: ref, Scope: fmt.Sprintf("group %q on %s", g.name, scope), Valid: fieldNames(g.fields),
		}
	}
	cands := make([]Candidate, len(found))
	for i, f := range found {
		cands[i] = Candidate{ID: f.ID, Label: f.Name}
	}
	return planka.CustomField{}, &AmbiguousError{Kind: "custom field", Query: ref, Candidates: cands}
}

// fieldPosition is the position that puts a field where place says among
// g's fields, leaving out skip, the one being moved.
func fieldPosition(g fieldGroup, place ListPlace, skip, scope string) (float64, error) {
	if place.After != "" && place.Before != "" {
		return 0, errors.New("give after or before, not both")
	}
	var ids []string
	var pos []float64
	for _, f := range g.fields {
		if f.ID != skip {
			ids, pos = append(ids, f.ID), append(pos, f.Position)
		}
	}
	anchor, err := findField(g, cmp.Or(place.After, place.Before), scope)
	if err != nil {
		return 0, err
	}
	if anchor.ID == skip {
		return 0, errors.New("a field cannot go after or before itself")
	}
	return between(pos, slices.Index(ids, anchor.ID), place.After != ""), nil
}

// checkFieldName trims the name of a field or a group (what says which) and
// checks it is not empty or too long.
func checkFieldName(what, name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", fmt.Errorf("%s name is empty", what)
	case jsLen(name) > maxFieldName:
		return "", fmt.Errorf("%s name is longer than %d characters", what, maxFieldName)
	}
	return name, nil
}

// checkNewFields checks fields to add: no name empty, too long or given
// twice, and none taken by a field the group has, case ignored. It returns
// them trimmed.
func checkNewFields(fields []NewField, taken []planka.CustomField) ([]NewField, error) {
	out := make([]NewField, len(fields))
	for i, f := range fields {
		name, err := checkFieldName("custom field", f.Name)
		if err != nil {
			return nil, err
		}
		if j := slices.IndexFunc(taken, func(t planka.CustomField) bool { return normalize(t.Name) == normalize(name) }); j >= 0 {
			return nil, fmt.Errorf("the group already has a field %q (id %s): pick another name", taken[j].Name, taken[j].ID)
		}
		if slices.ContainsFunc(out[:i], func(o NewField) bool { return normalize(o.Name) == normalize(name) }) {
			return nil, fmt.Errorf("field %q is given twice", name)
		}
		out[i] = NewField{Name: name, ShowOnFrontOfCard: f.ShowOnFrontOfCard}
	}
	return out, nil
}

// cutPlaces is the first maxGroupPlaces of places.
func cutPlaces(places []string) []string {
	return places[:min(len(places), maxGroupPlaces)]
}

// groupList is "N groups (place, place, … and M more)", for errors.
func groupList(places []string) string {
	shown := strings.Join(cutPlaces(places), ", ")
	if n := len(places) - maxGroupPlaces; n > 0 {
		shown += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Sprintf("%s (%s)", plural(len(places), "group"), shown)
}

// plural is "1 value" or "3 values".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// quoteAll quotes each name and joins them with commas.
func quoteAll(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(quoted, ", ")
}
