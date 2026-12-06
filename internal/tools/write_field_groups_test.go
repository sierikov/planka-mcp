package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/sierikov/planka-mcp/internal/service"
)

func TestCreateCustomFieldGroupOutput(t *testing.T) {
	groups := NewMockFieldGroupService(t)
	groups.EXPECT().Create(mock.Anything, service.CreateFieldGroup{
		Where: service.GroupPlace{Card: "Forgejo", Board: "Servers"}, From: "Context", Fields: []service.NewField{},
	}).Return(&service.FieldGroupResult{
		ID: "g1", Name: "Context", On: `card "Forgejo" on board "Servers"`, From: "Context",
		Fields: []service.FieldInfo{{Name: "Servers affected", ShowOnFrontOfCard: true}, {Name: "Services affected"}},
	}, nil)

	res := call(t, connect(t, Deps{FieldGroups: groups}), "create_custom_field_group",
		map[string]any{"card": "Forgejo", "board": "Servers", "from": "Context"})

	assert.False(t, res.IsError, resultText(t, res))
	assert.JSONEq(t, `{"id":"g1","name":"Context","on":"card \"Forgejo\" on board \"Servers\"","from":"Context",`+
		`"fields":[{"name":"Servers affected","show_on_front_of_card":true},{"name":"Services affected"}]}`, resultText(t, res))
}

func TestUpdateCustomFieldGroupPassesTheChanges(t *testing.T) {
	groups := NewMockFieldGroupService(t)
	groups.EXPECT().Update(mock.Anything, service.UpdateFieldGroup{
		Where: service.GroupPlace{Project: "Projects"}, Group: "Context", Name: new("Scope"),
		Fields: []service.FieldChange{
			{Field: "Servers affected", ShowOnFrontOfCard: new(false), Place: service.ListPlace{After: "Services affected"}},
		},
		AddFields: []service.NewField{{Name: "Owner", ShowOnFrontOfCard: true}},
	}).Return(&service.FieldGroupResult{ID: "bg", Name: "Scope", On: `project "Projects"`}, nil)

	res := call(t, connect(t, Deps{FieldGroups: groups}), "update_custom_field_group", map[string]any{
		"project": "Projects", "group": "Context", "name": "Scope",
		"fields":     []any{map[string]any{"field": "Servers affected", "show_on_front_of_card": false, "after": "Services affected"}},
		"add_fields": []any{map[string]any{"name": "Owner", "show_on_front_of_card": true}},
	})

	assert.False(t, res.IsError, resultText(t, res))
	assert.JSONEq(t, `{"id":"bg","name":"Scope","on":"project \"Projects\""}`, resultText(t, res))
}

func TestDeleteCustomFieldGroupOutput(t *testing.T) {
	t.Run("a group", func(t *testing.T) {
		groups := NewMockFieldGroupService(t)
		groups.EXPECT().Delete(mock.Anything, service.DeleteFieldGroup{Where: service.GroupPlace{Project: "P"}, Group: "Context", WithValues: true}).
			Return(&service.DeletedFieldGroup{
				ID: "bg", Name: "Context", On: `project "P"`, Group: true, Fields: []string{"Servers affected"},
				Groups: []string{`card "A" on board "B"`}, MoreGroups: 2, Values: 7,
			}, nil)

		res := call(t, connect(t, Deps{FieldGroups: groups}), "delete_custom_field_group",
			map[string]any{"project": "P", "group": "Context", "with_values": true})

		assert.False(t, res.IsError, resultText(t, res))
		assert.JSONEq(t, `{"deleted":"bg","name":"Context","on":"project \"P\"","fields":["Servers affected"],`+
			`"groups_deleted":["card \"A\" on board \"B\""],"more_groups":2,"values_deleted":7}`, resultText(t, res))
	})
	t.Run("some fields", func(t *testing.T) {
		groups := NewMockFieldGroupService(t)
		groups.EXPECT().Delete(mock.Anything, service.DeleteFieldGroup{Where: service.GroupPlace{Board: "B"}, Group: "Interview", Fields: []string{"Stage"}}).
			Return(&service.DeletedFieldGroup{ID: "gi", Name: "Interview", On: `board "B"`, Fields: []string{"Stage"}}, nil)

		res := call(t, connect(t, Deps{FieldGroups: groups}), "delete_custom_field_group",
			map[string]any{"board": "B", "group": "Interview", "fields": []string{"Stage"}})

		assert.False(t, res.IsError, resultText(t, res))
		assert.JSONEq(t, `{"name":"Interview","on":"board \"B\"","deleted_fields":["Stage"]}`, resultText(t, res))
	})
}

func TestGetBoardOutputListsCustomFieldGroups(t *testing.T) {
	catalog := NewMockCatalogService(t)
	catalog.EXPECT().GetBoard(mock.Anything, "b", "").Return(&service.Board{
		ID: "b1", Name: "B",
		FieldGroups:        []service.FieldGroupSummary{{Name: "Context", From: "Context", Fields: []string{"Servers affected"}}},
		ProjectFieldGroups: []service.FieldGroupSummary{{Name: "Context", Fields: []string{"Servers affected"}}, {Name: "Empty"}},
	}, nil)

	res := call(t, connect(t, Deps{Catalog: catalog}), "get_board", map[string]any{"board": "b"})

	assert.False(t, res.IsError, resultText(t, res))
	assert.JSONEq(t, `{"id":"b1","name":"B",`+
		`"custom_field_groups":[{"name":"Context","from":"Context","fields":["Servers affected"]}],`+
		`"project_custom_field_groups":[{"name":"Context","fields":["Servers affected"]},{"name":"Empty"}]}`, resultText(t, res))
}
