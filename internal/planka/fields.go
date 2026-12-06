package planka

import (
	"context"
	"encoding/json"
	"net/http"
)

// CreateBaseCustomFieldGroup adds a group of custom fields to a project. Its
// fields are added with CreateBaseCustomField. Planka allows it to project
// managers only.
func (c *Client) CreateBaseCustomFieldGroup(ctx context.Context, projectID, name string) (*BaseCustomFieldGroup, error) {
	body := map[string]string{"name": name}
	return send[BaseCustomFieldGroup](ctx, c, http.MethodPost, "/api/projects/"+pathParam(projectID)+"/base-custom-field-groups", body)
}

// UpdateBaseCustomFieldGroup renames a project's group of custom fields.
func (c *Client) UpdateBaseCustomFieldGroup(ctx context.Context, id, name string) (*BaseCustomFieldGroup, error) {
	body := map[string]string{"name": name}
	return send[BaseCustomFieldGroup](ctx, c, http.MethodPatch, "/api/base-custom-field-groups/"+pathParam(id), body)
}

// DeleteBaseCustomFieldGroup deletes a project's group of custom fields.
// Planka deletes with it every group made from it, on boards and cards, and
// all their values.
func (c *Client) DeleteBaseCustomFieldGroup(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/base-custom-field-groups/"+pathParam(id), nil, nil, nil)
}

// CreateCustomFieldGroupRequest is the body of POST
// /api/boards/:id/custom-field-groups and /api/cards/:id/custom-field-groups.
// A group made from a project's group (BaseCustomFieldGroupID) needs no Name:
// it then goes by the project group's.
type CreateCustomFieldGroupRequest struct {
	Position               float64 `json:"position"`
	Name                   *string `json:"name,omitempty"`
	BaseCustomFieldGroupID *string `json:"baseCustomFieldGroupId,omitempty"`
}

// CreateBoardCustomFieldGroup adds a group of custom fields to a board: every
// card of the board has its fields.
func (c *Client) CreateBoardCustomFieldGroup(ctx context.Context, boardID string, r CreateCustomFieldGroupRequest) (*CustomFieldGroup, error) {
	return send[CustomFieldGroup](ctx, c, http.MethodPost, "/api/boards/"+pathParam(boardID)+"/custom-field-groups", r)
}

// CreateCardCustomFieldGroup adds a group of custom fields to one card.
func (c *Client) CreateCardCustomFieldGroup(ctx context.Context, cardID string, r CreateCustomFieldGroupRequest) (*CustomFieldGroup, error) {
	return send[CustomFieldGroup](ctx, c, http.MethodPost, "/api/cards/"+pathParam(cardID)+"/custom-field-groups", r)
}

// UpdateCustomFieldGroupRequest is the body of PATCH
// /api/custom-field-groups/:id. Only the fields that are Set are sent.
type UpdateCustomFieldGroupRequest struct {
	Name     Optional[string]
	Position Optional[float64]
}

// MarshalJSON emits only the Set fields.
func (r UpdateCustomFieldGroupRequest) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	put(m, "name", r.Name)
	put(m, "position", r.Position)
	return json.Marshal(m)
}

// UpdateCustomFieldGroup renames or moves a board's or a card's group.
func (c *Client) UpdateCustomFieldGroup(ctx context.Context, id string, r UpdateCustomFieldGroupRequest) (*CustomFieldGroup, error) {
	return send[CustomFieldGroup](ctx, c, http.MethodPatch, "/api/custom-field-groups/"+pathParam(id), r)
}

// DeleteCustomFieldGroup deletes a board's or a card's group, with its fields
// and their values.
func (c *Client) DeleteCustomFieldGroup(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/custom-field-groups/"+pathParam(id), nil, nil, nil)
}

// CreateCustomFieldRequest is the body that adds a field to a group.
type CreateCustomFieldRequest struct {
	Position          float64 `json:"position"`
	Name              string  `json:"name"`
	ShowOnFrontOfCard bool    `json:"showOnFrontOfCard"`
}

// CreateBaseCustomField adds a field to a project's group. Every group made
// from that group has it.
func (c *Client) CreateBaseCustomField(ctx context.Context, baseGroupID string, r CreateCustomFieldRequest) (*CustomField, error) {
	return send[CustomField](ctx, c, http.MethodPost, "/api/base-custom-field-groups/"+pathParam(baseGroupID)+"/custom-fields", r)
}

// CreateCustomField adds a field to a board's or a card's group.
func (c *Client) CreateCustomField(ctx context.Context, groupID string, r CreateCustomFieldRequest) (*CustomField, error) {
	return send[CustomField](ctx, c, http.MethodPost, "/api/custom-field-groups/"+pathParam(groupID)+"/custom-fields", r)
}

// UpdateCustomFieldRequest is the body of PATCH /api/custom-fields/:id. Only
// the fields that are Set are sent.
type UpdateCustomFieldRequest struct {
	Name              Optional[string]
	Position          Optional[float64]
	ShowOnFrontOfCard Optional[bool]
}

// MarshalJSON emits only the Set fields.
func (r UpdateCustomFieldRequest) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	put(m, "name", r.Name)
	put(m, "position", r.Position)
	put(m, "showOnFrontOfCard", r.ShowOnFrontOfCard)
	return json.Marshal(m)
}

// UpdateCustomField renames or moves a field, or shows or hides it on the
// front of cards. A field of a project's group changes in every group made
// from it.
func (c *Client) UpdateCustomField(ctx context.Context, id string, r UpdateCustomFieldRequest) (*CustomField, error) {
	return send[CustomField](ctx, c, http.MethodPatch, "/api/custom-fields/"+pathParam(id), r)
}

// DeleteCustomField deletes a field and its values on every card.
func (c *Client) DeleteCustomField(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/custom-fields/"+pathParam(id), nil, nil, nil)
}
