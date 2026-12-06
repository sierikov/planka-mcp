package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sierikov/planka-mcp/internal/service"
)

type newFieldInput struct {
	Name              string `json:"name" jsonschema:"the field's name; it must differ from the group's other fields"`
	ShowOnFrontOfCard bool   `json:"show_on_front_of_card,omitempty" jsonschema:"show the field's value on the front of the card (default false)"`
}

type createFieldGroupInput struct {
	Project string          `json:"project,omitempty" jsonschema:"project ID or name, for a project group: boards and cards of the project can have groups made from it"`
	Board   string          `json:"board,omitempty" jsonschema:"board ID, URL or name, for a board group: every card of the board has its fields; with card, the board to look on for the card"`
	Card    string          `json:"card,omitempty" jsonschema:"card ID, card URL, or title (or part of it), for one card's own group; a match in the description alone is refused"`
	Name    string          `json:"name,omitempty" jsonschema:"the group's name; it must differ from the other groups there (a card's group also from its board's). With from it defaults to the project group's name"`
	From    string          `json:"from,omitempty" jsonschema:"for a board or card group: a project group of the board's project (name or ID) to make it from; the new group has that group's fields, and changes to them reach it"`
	Fields  []newFieldInput `json:"fields,omitempty" jsonschema:"the group's fields, in order; not with from"`
	After   string          `json:"after,omitempty" jsonschema:"for a board or card group: put it right after this group there (exact name or ID); default last"`
	Before  string          `json:"before,omitempty" jsonschema:"for a board or card group: put it right before this group there (exact name or ID)"`
}

type fieldChangeInput struct {
	Field             string  `json:"field" jsonschema:"the field to change, by exact name or ID"`
	Name              *string `json:"name,omitempty" jsonschema:"new name; it must differ from the group's other fields"`
	ShowOnFrontOfCard *bool   `json:"show_on_front_of_card,omitempty" jsonschema:"show (true) or hide (false) the field's value on the front of the card"`
	After             string  `json:"after,omitempty" jsonschema:"move the field right after this field of the group (exact name or ID)"`
	Before            string  `json:"before,omitempty" jsonschema:"move the field right before this field of the group (exact name or ID)"`
}

type updateFieldGroupInput struct {
	Project   string             `json:"project,omitempty" jsonschema:"project ID or name, for a project group: boards and cards of the project can have groups made from it"`
	Board     string             `json:"board,omitempty" jsonschema:"board ID, URL or name, for a board group: every card of the board has its fields; with card, the board to look on for the card"`
	Card      string             `json:"card,omitempty" jsonschema:"card ID, card URL, or title (or part of it), for one card's own group; a match in the description alone is refused"`
	Group     string             `json:"group" jsonschema:"the group to change, by exact name or ID"`
	Name      *string            `json:"name,omitempty" jsonschema:"new name; it must differ from the other groups there"`
	After     string             `json:"after,omitempty" jsonschema:"move a board or card group right after this group there (exact name or ID)"`
	Before    string             `json:"before,omitempty" jsonschema:"move a board or card group right before this group there (exact name or ID)"`
	Fields    []fieldChangeInput `json:"fields,omitempty" jsonschema:"fields to rename, show or hide, or move, applied in order"`
	AddFields []newFieldInput    `json:"add_fields,omitempty" jsonschema:"fields to add at the end of the group, in order"`
}

type deleteFieldGroupInput struct {
	Project    string   `json:"project,omitempty" jsonschema:"project ID or name, for a project group: boards and cards of the project can have groups made from it"`
	Board      string   `json:"board,omitempty" jsonschema:"board ID, URL or name, for a board group: every card of the board has its fields; with card, the board to look on for the card"`
	Card       string   `json:"card,omitempty" jsonschema:"card ID, card URL, or title (or part of it), for one card's own group; a match in the description alone is refused"`
	Group      string   `json:"group" jsonschema:"the group to delete, or whose fields to delete, by exact name or ID"`
	Fields     []string `json:"fields,omitempty" jsonschema:"delete only these fields of the group (exact names or IDs) and keep the group"`
	WithValues bool     `json:"with_values,omitempty" jsonschema:"also delete what is filled in: the values on cards and, for a project group, the groups made from it (default false: a delete that would take any of it is refused)"`
}

// fieldGroupOut is a group of custom fields after a write. On says where it
// is; from names the project group it is made from.
type fieldGroupOut struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	On     string          `json:"on"`
	From   string          `json:"from,omitempty"`
	Fields []groupFieldOut `json:"fields,omitempty"`
}

// groupFieldOut is a field of a group; ShowOnFrontOfCard is left out when
// false.
type groupFieldOut struct {
	Name              string `json:"name"`
	ShowOnFrontOfCard bool   `json:"show_on_front_of_card,omitzero"`
}

// deletedFieldGroupOut confirms a delete. A deleted group has deleted (its ID)
// and fields; a delete of some fields only has deleted_fields. groups_deleted
// names the groups made from a deleted project group, more_groups counts the
// ones left out.
type deletedFieldGroupOut struct {
	Deleted       string   `json:"deleted,omitempty"`
	Name          string   `json:"name"`
	On            string   `json:"on"`
	Fields        []string `json:"fields,omitempty"`
	DeletedFields []string `json:"deleted_fields,omitempty"`
	GroupsDeleted []string `json:"groups_deleted,omitempty"`
	MoreGroups    int      `json:"more_groups,omitzero"`
	ValuesDeleted int      `json:"values_deleted,omitzero"`
}

// registerFieldGroupTools adds the tools that create, change and delete
// groups of custom fields. set_custom_fields sets a card's values.
func registerFieldGroupTools(server *mcp.Server, groups FieldGroupService) {
	addTool(server, &mcp.Tool{
		Name:  "create_custom_field_group",
		Title: "Create custom field group",
		Description: "Use this to add a group of custom fields to a Planka project (project), to a board, whose fields every card of the board then has (board), " +
			"or to one card (card). A board or card group can be made from one of the project's groups with from, for example to give a card " +
			"that group's fields: it has the project group's fields, and changes to them reach it. " +
			"Planka allows a project's groups to its managers only, a board's and a card's to the board's editors. " +
			"Returns the group (id, name, on, from, fields).",
		Annotations: additive,
	}, createFieldGroup(groups))

	addTool(server, &mcp.Tool{
		Name:  "update_custom_field_group",
		Title: "Update custom field group",
		Description: "Use this to rename or move a group of custom fields in Planka, to rename, show or hide, or move its fields, and to add fields at its end. " +
			"Fields you leave out stay as they are. A group made from a project group has that group's fields: change them on the project group (project), " +
			"which changes them in every group made from it. get_board lists the board's and the project's groups, get_card a card's. " +
			"Returns the group (id, name, on, from, fields).",
		Annotations: idempotent,
	}, updateFieldGroup(groups))

	addTool(server, &mcp.Tool{
		Name:  "delete_custom_field_group",
		Title: "Delete custom field group",
		Description: "Use this only when a group of custom fields in Planka, or some of its fields (fields), must go. Planka deletes the values filled in on cards with them, " +
			"and with a project group every group made from it, so a delete that would take any of that is refused unless with_values=true. " +
			"To clear a card's values, use set_custom_fields with empty values instead. Returns what was deleted.",
		Annotations: destructive,
	}, deleteFieldGroup(groups))
}

func createFieldGroup(groups FieldGroupService) func(context.Context, *mcp.CallToolRequest, createFieldGroupInput) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in createFieldGroupInput) (*mcp.CallToolResult, any, error) {
		res, err := groups.Create(ctx, service.CreateFieldGroup{
			Where: service.GroupPlace{Project: in.Project, Board: in.Board, Card: in.Card},
			Name:  in.Name, From: in.From, Fields: toNewFields(in.Fields),
			Place: service.ListPlace{After: in.After, Before: in.Before},
		})
		if err != nil {
			return errorResult(err)
		}
		return jsonResult(toFieldGroupOut(res))
	}
}

func updateFieldGroup(groups FieldGroupService) func(context.Context, *mcp.CallToolRequest, updateFieldGroupInput) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in updateFieldGroupInput) (*mcp.CallToolResult, any, error) {
		changes := make([]service.FieldChange, len(in.Fields))
		for i, c := range in.Fields {
			changes[i] = service.FieldChange{
				Field: c.Field, Name: c.Name, ShowOnFrontOfCard: c.ShowOnFrontOfCard,
				Place: service.ListPlace{After: c.After, Before: c.Before},
			}
		}
		res, err := groups.Update(ctx, service.UpdateFieldGroup{
			Where: service.GroupPlace{Project: in.Project, Board: in.Board, Card: in.Card},
			Group: in.Group, Name: in.Name, Place: service.ListPlace{After: in.After, Before: in.Before},
			Fields: changes, AddFields: toNewFields(in.AddFields),
		})
		if err != nil {
			return errorResult(err)
		}
		return jsonResult(toFieldGroupOut(res))
	}
}

func deleteFieldGroup(groups FieldGroupService) func(context.Context, *mcp.CallToolRequest, deleteFieldGroupInput) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in deleteFieldGroupInput) (*mcp.CallToolResult, any, error) {
		res, err := groups.Delete(ctx, service.DeleteFieldGroup{
			Where: service.GroupPlace{Project: in.Project, Board: in.Board, Card: in.Card},
			Group: in.Group, Fields: in.Fields, WithValues: in.WithValues,
		})
		if err != nil {
			return errorResult(err)
		}
		out := deletedFieldGroupOut{Name: res.Name, On: res.On, ValuesDeleted: res.Values}
		if res.Group {
			out.Deleted, out.Fields, out.GroupsDeleted, out.MoreGroups = res.ID, res.Fields, res.Groups, res.MoreGroups
		} else {
			out.DeletedFields = res.Fields
		}
		return jsonResult(out)
	}
}

func toNewFields(in []newFieldInput) []service.NewField {
	out := make([]service.NewField, len(in))
	for i, f := range in {
		out[i] = service.NewField{Name: f.Name, ShowOnFrontOfCard: f.ShowOnFrontOfCard}
	}
	return out
}

func toFieldGroupOut(g *service.FieldGroupResult) fieldGroupOut {
	out := fieldGroupOut{ID: g.ID, Name: g.Name, On: g.On, From: g.From}
	for _, f := range g.Fields {
		out.Fields = append(out.Fields, groupFieldOut{Name: f.Name, ShowOnFrontOfCard: f.ShowOnFrontOfCard})
	}
	return out
}
