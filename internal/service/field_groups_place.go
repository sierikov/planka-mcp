package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/sierikov/planka-mcp/internal/planka"
)

// load reads the place a write names. A board or a card stays locked until
// pl.unlock.
func (s *FieldGroups) load(ctx context.Context, w GroupPlace) (*groupPlace, error) {
	pl, err := s.lockPlace(ctx, w)
	if err != nil {
		return nil, err
	}
	if pl.projects, err = s.cards.catalog.projects.Projects(ctx); err != nil {
		pl.unlock()
		return nil, err
	}
	switch pl.kind {
	case placeProject:
		if pl.project, err = pickProject(pl.projects, strings.TrimSpace(w.Project)); err != nil {
			return nil, err
		}
		pl.scope = fmt.Sprintf("project %q", pl.project.Name)
		pl.groups = projectGroups(pl.projects, pl.project.ID)
		return pl, nil
	case placeBoard:
		pl.groups = boardGroups(pl.snap.resp, pl.projects)
	default:
		pl.groups = cardGroups(pl.card, pl.snap.resp, pl.projects)
	}
	if i := slices.IndexFunc(pl.projects.Items, func(p planka.Project) bool { return p.ID == pl.snap.resp.Item.ProjectID }); i >= 0 {
		pl.project = pl.projects.Items[i]
	}
	return pl, nil
}

// lockPlace checks which place w names, and finds and locks its board, and
// reads its card, when it is a board or a card.
func (s *FieldGroups) lockPlace(ctx context.Context, w GroupPlace) (*groupPlace, error) {
	project, board, card := strings.TrimSpace(w.Project), strings.TrimSpace(w.Board), strings.TrimSpace(w.Card)
	pl := &groupPlace{kind: placeProject, unlock: func() {}}
	var err error
	switch {
	case project != "" && (board != "" || card != ""):
		return nil, errors.New("give project for a project group, or board or card for theirs, not both")
	case card != "":
		pl.kind = placeCard
		var id string
		if id, pl.snap, pl.unlock, err = s.cards.lockCard(ctx, CardRef{Ref: card, Board: board}); err != nil {
			return nil, err
		}
		if pl.card, err = s.cards.cards.Card(ctx, id); err != nil {
			pl.unlock()
			return nil, notFound("card", id, err)
		}
		pl.scope = cardScope(pl.card) + " on " + pl.snap.scope()
	case board != "":
		pl.kind = placeBoard
		if pl.snap, pl.unlock, err = s.cards.lockBoardRef(ctx, board); err != nil {
			return nil, err
		}
		pl.scope = pl.snap.scope()
	case project == "":
		return nil, errors.New("say where the group is: give project, board or card")
	}
	return pl, nil
}

// find finds a group of the place: by ID, or by its exact name, case and
// surrounding space ignored.
func (pl *groupPlace) find(ref string) (fieldGroup, error) {
	g, err := pickGroup("custom field group", pl.groups, ref, pl.scope)
	var unk *UnknownNameError
	if errors.As(err, &unk) {
		unk.Hint = pl.elsewhere(ref)
	}
	return g, err
}

// projectGroup finds a group of the board's project, to make a group from.
func (pl *groupPlace) projectGroup(ref string) (fieldGroup, error) {
	g, err := pickGroup("project group", projectGroups(pl.projects, pl.project.ID), ref, fmt.Sprintf("project %q", pl.project.Name))
	var unk *UnknownNameError
	if errors.As(err, &unk) {
		unk.Hint = fmt.Sprintf("make one with create_custom_field_group project=%q", pl.project.Name)
	}
	return g, err
}

// pickGroup finds a group among groups by ID or exact name. Several groups of
// that name are an AmbiguousError with their IDs; none an UnknownNameError.
func pickGroup(kind string, groups []fieldGroup, ref, scope string) (fieldGroup, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return fieldGroup{}, fmt.Errorf("%s is empty: give its name or ID", kind)
	}
	if g, ok := byID(ref, groups, func(g fieldGroup) string { return g.id }); ok {
		return g, nil
	}
	var found []fieldGroup
	for _, g := range groups {
		if normalize(g.name) == normalize(ref) {
			found = append(found, g)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		names := make([]string, len(groups))
		for i, g := range groups {
			names[i] = g.name
		}
		return fieldGroup{}, &UnknownNameError{Kind: kind, Name: ref, Scope: scope, Valid: names}
	}
	cands := make([]Candidate, len(found))
	for i, g := range found {
		cands[i] = Candidate{ID: g.id, Label: g.name}
	}
	return fieldGroup{}, &AmbiguousError{Kind: kind, Query: ref, Candidates: cands}
}

// elsewhere says where else a group called name is, when the caller may have
// meant that place: a card's board, or a board's project.
func (pl *groupPlace) elsewhere(name string) string {
	switch pl.kind {
	case placeCard:
		for _, g := range boardGroups(pl.snap.resp, pl.projects) {
			if normalize(g.name) == normalize(name) {
				return fmt.Sprintf("%q is a group of %s, which every card of the board has: to change it, leave card out", g.name, pl.snap.scope())
			}
		}
	case placeBoard:
		for _, g := range projectGroups(pl.projects, pl.project.ID) {
			if normalize(g.name) == normalize(name) {
				return fmt.Sprintf("%q is a group of project %q: to change it, give project instead of board", g.name, pl.project.Name)
			}
		}
	}
	return ""
}

// uniqueGroupName refuses a name another group of the place has, case
// ignored; skip is the group being renamed. A card's group must also differ
// from its board's groups, whose fields the card has too.
func (pl *groupPlace) uniqueGroupName(name, skip string) error {
	for _, g := range pl.groups {
		if g.id != skip && normalize(g.name) == normalize(name) {
			return fmt.Errorf("%s already has a custom field group %q (id %s): pick another name", pl.scope, g.name, g.id)
		}
	}
	if pl.kind == placeCard {
		for _, g := range boardGroups(pl.snap.resp, pl.projects) {
			if normalize(g.name) == normalize(name) {
				return fmt.Errorf("%s has a custom field group %q, and every card of the board has its fields: pick another name", pl.snap.scope(), g.name)
			}
		}
	}
	return nil
}

// groupPatch is the PATCH that renames or moves g: the parts that change.
func (pl *groupPlace) groupPatch(g fieldGroup, name *string, place ListPlace) (planka.UpdateCustomFieldGroupRequest, error) {
	var patch planka.UpdateCustomFieldGroupRequest
	if name != nil && *name != g.name {
		if err := pl.uniqueGroupName(*name, g.id); err != nil {
			return patch, err
		}
		patch.Name = planka.Some(*name)
	}
	if place != (ListPlace{}) {
		pos, err := pl.groupPosition(place, g.id)
		if err != nil {
			return patch, err
		}
		patch.Position = planka.Some(pos)
	}
	return patch, nil
}

// groupPosition is the position that puts a group where place says among
// the place's groups (see between), leaving out skip, the one being moved.
// With place empty it goes last. A project's groups have no order.
func (pl *groupPlace) groupPosition(place ListPlace, skip string) (float64, error) {
	if place.After != "" && place.Before != "" {
		return 0, errors.New("give after or before, not both")
	}
	ref := cmp.Or(place.After, place.Before)
	if ref != "" && pl.kind == placeProject {
		return 0, errors.New("a project's groups have no order: leave after and before out")
	}
	var ids []string
	var pos []float64
	for _, g := range pl.groups {
		if g.id != skip {
			ids, pos = append(ids, g.id), append(pos, g.position)
		}
	}
	if ref == "" {
		return bottomPosition(pos), nil
	}
	anchor, err := pl.find(ref)
	if err != nil {
		return 0, err
	}
	if anchor.id == skip {
		return 0, errors.New("a group cannot go after or before itself")
	}
	return between(pos, slices.Index(ids, anchor.id), place.After != ""), nil
}

// values counts the values the group holds, of the fields fieldIDs only when
// given: on the cards in the board's lists, or on the card.
func (pl *groupPlace) values(groupID string, fieldIDs []string) int {
	if pl.kind == placeCard {
		return countValues(pl.card.Included.CustomFieldValues, groupID, fieldIDs)
	}
	return countValues(pl.snap.resp.Included.CustomFieldValues, groupID, fieldIDs)
}

// cards names the cards that hold a board's or a card's values, for errors.
func (pl *groupPlace) cards() string {
	if pl.kind == placeCard {
		return cardScope(pl.card)
	}
	return "cards of " + pl.snap.scope()
}

// rights explains Planka refusing a group write: a project's groups are for
// its managers, a board's and a card's for the board's editors.
func (pl *groupPlace) rights(err error, id string) error {
	if pl.kind == placeProject {
		return managerOnly(err, "change its custom field groups")
	}
	var api *planka.APIError
	if errors.As(err, &api) && api.Status == http.StatusForbidden {
		return fmt.Errorf("only an editor of %s can change its custom field groups, and Planka refused (HTTP 403)", pl.snap.scope())
	}
	if id == "" {
		return err
	}
	return notFound("custom field group", id, err)
}

// result is g as a write returns it.
func (pl *groupPlace) result(g fieldGroup) *FieldGroupResult {
	out := &FieldGroupResult{ID: g.id, Name: g.name, On: pl.scope}
	if g.from != nil {
		out.From = g.from.Name
	}
	for _, f := range g.fields {
		out.Fields = append(out.Fields, FieldInfo{Name: f.Name, ShowOnFrontOfCard: f.ShowOnFrontOfCard})
	}
	return out
}

// addFields adds fields at the end of g and returns g's fields after. A
// failure names the fields added before it.
func (s *FieldGroups) addFields(ctx context.Context, pl *groupPlace, g fieldGroup, fields []NewField) ([]planka.CustomField, error) {
	out := slices.Clone(g.fields)
	var added []string
	for _, f := range fields {
		pos := make([]float64, len(out))
		for i, have := range out {
			pos[i] = have.Position
		}
		req := planka.CreateCustomFieldRequest{Position: bottomPosition(pos), Name: f.Name, ShowOnFrontOfCard: f.ShowOnFrontOfCard}
		var created *planka.CustomField
		var err error
		if pl.kind == placeProject {
			created, err = s.api.CreateBaseCustomField(ctx, g.id, req)
		} else {
			created, err = s.api.CreateCustomField(ctx, g.id, req)
		}
		if err != nil {
			err = pl.rights(err, g.id)
			if len(added) > 0 {
				return nil, fmt.Errorf("fields %s were added, but adding field %q failed: %w", quoteAll(added), f.Name, err)
			}
			return nil, fmt.Errorf("adding field %q failed: %w", f.Name, err)
		}
		out, added = append(out, *created), append(added, f.Name)
	}
	return out, nil
}

// madeFrom reads every board of the project and finds the groups made from
// the project group baseID, as places, and the values they hold on the cards
// in the boards' lists, of the fields fieldIDs only when given.
func (s *FieldGroups) madeFrom(ctx context.Context, pl *groupPlace, baseID string, fieldIDs []string) (places []string, values int, err error) {
	var boards []planka.Board
	for _, b := range pl.projects.Included.Boards {
		if b.ProjectID == pl.project.ID {
			boards = append(boards, b)
		}
	}
	slices.SortFunc(boards, func(a, b planka.Board) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})
	for _, b := range boards {
		resp, err := s.cards.boards.Board(ctx, b.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("reading board %q, to find the groups made from the project group: %w", b.Name, err)
		}
		p, v := madeFromOn(resp, baseID, fieldIDs)
		places, values = append(places, p...), values+v
	}
	return places, values, nil
}

// madeFromOn is madeFrom for one board.
func madeFromOn(resp *planka.BoardResponse, baseID string, fieldIDs []string) (places []string, values int) {
	titles := make(map[string]string, len(resp.Included.Cards))
	for _, c := range resp.Included.Cards {
		titles[c.ID] = c.Name
	}
	board := resp.Item.Name
	for _, g := range resp.Included.CustomFieldGroups {
		if g.BaseCustomFieldGroupID == nil || *g.BaseCustomFieldGroupID != baseID {
			continue
		}
		switch {
		case g.CardID == nil:
			places = append(places, fmt.Sprintf("board %q", board))
		case titles[*g.CardID] != "":
			places = append(places, fmt.Sprintf("card %q on board %q", titles[*g.CardID], board))
		default:
			places = append(places, fmt.Sprintf("card %s on board %q", *g.CardID, board))
		}
		values += countValues(resp.Included.CustomFieldValues, g.ID, fieldIDs)
	}
	return places, values
}

// countValues counts the values of vs in the group groupID, of the fields
// fieldIDs only when given.
func countValues(vs []planka.CustomFieldValue, groupID string, fieldIDs []string) int {
	n := 0
	for _, v := range vs {
		if v.CustomFieldGroupID == groupID && (len(fieldIDs) == 0 || slices.Contains(fieldIDs, v.CustomFieldID)) {
			n++
		}
	}
	return n
}

// projectGroups is the project's groups in the order they were made, each
// with its fields.
func projectGroups(resp *planka.ProjectsResponse, projectID string) []fieldGroup {
	var out []fieldGroup
	for _, b := range resp.Included.BaseCustomFieldGroups {
		if b.ProjectID == projectID {
			out = append(out, fieldGroup{id: b.ID, name: b.Name, fields: baseFields(resp, b.ID)})
		}
	}
	slices.SortFunc(out, func(a, b fieldGroup) int { return cmp.Or(cmp.Compare(len(a.id), len(b.id)), cmp.Compare(a.id, b.id)) })
	return out
}

// boardGroups is the board's own groups, in order; the board response also
// carries its cards' groups, which are left out.
func boardGroups(resp *planka.BoardResponse, projects *planka.ProjectsResponse) []fieldGroup {
	return toFieldGroups(resp.Included.CustomFieldGroups, resp.Included.CustomFields, projects, func(g planka.CustomFieldGroup) bool {
		return g.BoardID != nil && *g.BoardID == resp.Item.ID
	})
}

// cardGroups is the card's own groups, in order.
func cardGroups(cr *planka.CardResponse, board *planka.BoardResponse, projects *planka.ProjectsResponse) []fieldGroup {
	groups := slices.Concat(board.Included.CustomFieldGroups, cr.Included.CustomFieldGroups)
	fields := slices.Concat(board.Included.CustomFields, cr.Included.CustomFields)
	return toFieldGroups(groups, fields, projects, func(g planka.CustomFieldGroup) bool {
		return g.CardID != nil && *g.CardID == cr.Item.ID
	})
}

// toFieldGroups turns the groups that keep accepts into fieldGroups, each
// once, by position. A group made from a project group gets that group's
// fields, and its name when it has none.
func toFieldGroups(groups []planka.CustomFieldGroup, fields []planka.CustomField, projects *planka.ProjectsResponse,
	keep func(planka.CustomFieldGroup) bool,
) []fieldGroup {
	var out []fieldGroup
	for _, g := range groups {
		if !keep(g) || slices.ContainsFunc(out, func(have fieldGroup) bool { return have.id == g.ID }) {
			continue
		}
		fg := fieldGroup{id: g.ID, name: deref(g.Name), position: g.Position}
		if g.BaseCustomFieldGroupID != nil {
			fg.from = &planka.BaseCustomFieldGroup{ID: *g.BaseCustomFieldGroupID}
			for _, b := range projects.Included.BaseCustomFieldGroups {
				if b.ID == *g.BaseCustomFieldGroupID {
					fg.from = &b
				}
			}
			fg.name = cmp.Or(fg.name, fg.from.Name)
			fg.fields = baseFields(projects, fg.from.ID)
		} else {
			for _, f := range fields {
				if f.CustomFieldGroupID == g.ID && !slices.ContainsFunc(fg.fields, func(have planka.CustomField) bool { return have.ID == f.ID }) {
					fg.fields = append(fg.fields, f)
				}
			}
			sortCustomFields(fg.fields)
		}
		out = append(out, fg)
	}
	slices.SortFunc(out, func(a, b fieldGroup) int { return cmp.Or(cmp.Compare(a.position, b.position), cmp.Compare(a.id, b.id)) })
	return out
}

// baseFields is the fields of the project group baseID, in order.
func baseFields(resp *planka.ProjectsResponse, baseID string) []planka.CustomField {
	var out []planka.CustomField
	for _, f := range resp.Included.CustomFields {
		if f.BaseCustomFieldGroupID != nil && *f.BaseCustomFieldGroupID == baseID {
			out = append(out, f)
		}
	}
	sortCustomFields(out)
	return out
}

// sortCustomFields orders fields as Planka shows them: by position, ties by ID.
func sortCustomFields(fields []planka.CustomField) {
	slices.SortStableFunc(fields, func(a, b planka.CustomField) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
	})
}

func fieldNames(fields []planka.CustomField) []string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	return names
}

// fieldGroupSummaries is groups as get_board lists them.
func fieldGroupSummaries(groups []fieldGroup) []FieldGroupSummary {
	out := make([]FieldGroupSummary, len(groups))
	for i, g := range groups {
		out[i] = FieldGroupSummary{Name: g.name, Fields: fieldNames(g.fields)}
		if g.from != nil {
			out[i].From = g.from.Name
		}
	}
	return out
}
