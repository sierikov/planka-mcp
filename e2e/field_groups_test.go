//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type (
	fieldGroupResult struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		On     string `json:"on"`
		From   string `json:"from"`
		Fields []struct {
			Name              string `json:"name"`
			ShowOnFrontOfCard bool   `json:"show_on_front_of_card"`
		} `json:"fields"`
	}
	boardFieldGroup struct {
		Name   string   `json:"name"`
		From   string   `json:"from"`
		Fields []string `json:"fields"`
	}
	boardGroups struct {
		Board   []boardFieldGroup `json:"custom_field_groups"`
		Project []boardFieldGroup `json:"project_custom_field_groups"`
	}
	deletedFieldGroup struct {
		Deleted       string   `json:"deleted"`
		Name          string   `json:"name"`
		Fields        []string `json:"fields"`
		DeletedFields []string `json:"deleted_fields"`
		GroupsDeleted []string `json:"groups_deleted"`
		ValuesDeleted int      `json:"values_deleted"`
	}
)

func (g fieldGroupResult) fieldNames() []string {
	names := make([]string, len(g.Fields))
	for i, f := range g.Fields {
		names[i] = f.Name
	}
	return names
}

// TestCustomFieldGroupTools makes a project group, gives one card a group made
// from it and fills in a field, changes the project group's fields (the card
// sees the change), manages a board group's fields, and deletes both groups:
// the project group only with with_values, as a card's value goes with it.
func TestCustomFieldGroupTools(t *testing.T) {
	_, b := newFlowBoard(t)
	p := requirePlanka(t)
	server := p.newCard(t, b, "Open", "Server A")
	s := connectStdio(t, env.key)

	project := callInto[fieldGroupResult](t, s, "create_custom_field_group", map[string]any{
		"project": b.ProjectID, "name": "Context",
		"fields": []any{map[string]any{"name": "Servers affected", "show_on_front_of_card": true}, map[string]any{"name": "Services affected"}},
	})
	assert.Equal(t, []string{"Servers affected", "Services affected"}, project.fieldNames())
	assert.True(t, project.Fields[0].ShowOnFrontOfCard)

	own := callInto[fieldGroupResult](t, s, "create_custom_field_group", map[string]any{"card": server, "from": "context"})
	assert.Equal(t, "Context", own.Name)
	assert.Equal(t, "Context", own.From)
	assert.Equal(t, []string{"Servers affected", "Services affected"}, own.fieldNames())
	callInto[map[string]any](t, s, "set_custom_fields", map[string]any{"card": server, "fields": map[string]any{"Servers affected": "nas"}})

	groups := callInto[boardGroups](t, s, "get_board", map[string]any{"board": b.ID})
	assert.Empty(t, groups.Board, "a card's own group is not the board's")
	assert.Equal(t, []boardFieldGroup{{Name: "Context", Fields: []string{"Servers affected", "Services affected"}}}, groups.Project)

	changed := callInto[fieldGroupResult](t, s, "update_custom_field_group", map[string]any{
		"project": b.ProjectID, "group": "Context",
		"fields":     []any{map[string]any{"field": "Servers affected", "name": "Hosts"}},
		"add_fields": []any{map[string]any{"name": "Owner"}},
	})
	assert.Equal(t, []string{"Hosts", "Services affected", "Owner"}, changed.fieldNames())
	card := callInto[cardDetail](t, s, "get_card", map[string]any{"card": server})
	require.Len(t, card.CustomFields, 1)
	require.Len(t, card.CustomFields[0].Fields, 1)
	assert.Equal(t, "Hosts", card.CustomFields[0].Fields[0].Name, "the card's group has the project group's fields")
	assert.Equal(t, "nas", card.CustomFields[0].Fields[0].Value)
	assert.Equal(t, []string{"Services affected", "Owner"}, card.CustomFields[0].Unset)

	callInto[fieldGroupResult](t, s, "create_custom_field_group", map[string]any{
		"board": b.ID, "name": "Interview", "fields": []any{map[string]any{"name": "Date"}, map[string]any{"name": "Stage"}},
	})
	moved := callInto[fieldGroupResult](t, s, "update_custom_field_group", map[string]any{
		"board": b.ID, "group": "interview", "name": "Interviews",
		"fields": []any{map[string]any{"field": "Date", "after": "Stage"}},
	})
	assert.Equal(t, "Interviews", moved.Name)
	assert.Equal(t, []string{"Stage", "Date"}, moved.fieldNames())
	text, isError := call(t, s, "create_custom_field_group", map[string]any{"card": server, "name": "interviews"})
	require.True(t, isError, text)
	assert.Contains(t, text, "every card of the board has its fields: pick another name")

	gone := callInto[deletedFieldGroup](t, s, "delete_custom_field_group", map[string]any{"board": b.ID, "group": "Interviews", "fields": []string{"stage"}})
	assert.Equal(t, []string{"Stage"}, gone.DeletedFields)
	assert.Empty(t, gone.Deleted, "the group stays")
	groups = callInto[boardGroups](t, s, "get_board", map[string]any{"board": b.ID})
	assert.Equal(t, []boardFieldGroup{{Name: "Interviews", Fields: []string{"Date"}}}, groups.Board)

	text, isError = call(t, s, "delete_custom_field_group", map[string]any{"project": b.ProjectID, "group": "Context"})
	require.True(t, isError, text)
	assert.Contains(t, text, `is used by 1 group (card "Server A" on board "`+b.Name+`"), which hold 1 value`)
	assert.Contains(t, text, "with_values=true")
	deleted := callInto[deletedFieldGroup](t, s, "delete_custom_field_group", map[string]any{"project": b.ProjectID, "group": "Context", "with_values": true})
	assert.Equal(t, project.ID, deleted.Deleted)
	assert.Equal(t, []string{`card "Server A" on board "` + b.Name + `"`}, deleted.GroupsDeleted)
	assert.Equal(t, 1, deleted.ValuesDeleted)
	left := callInto[cardDetail](t, s, "get_card", map[string]any{"card": server}).CustomFields
	require.Len(t, left, 1, "Planka deleted the card's Context group with it: %+v", left)
	assert.Equal(t, "Interviews", left[0].Group, "only the board's group is left")

	board := callInto[deletedFieldGroup](t, s, "delete_custom_field_group", map[string]any{"board": b.ID, "group": "Interviews"})
	assert.Equal(t, []string{"Date"}, board.Fields)
	assert.Empty(t, callInto[boardGroups](t, s, "get_board", map[string]any{"board": b.ID}).Board)
}
