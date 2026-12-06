package planka

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomFieldGroupWrites(t *testing.T) {
	item := map[string]any{"item": map[string]any{"id": "x1", "name": "Context"}}
	tests := []struct {
		name, method, path, body string
		call                     func(context.Context, *Client) error
	}{
		{"create project group", http.MethodPost, "/api/projects/p1/base-custom-field-groups", `{"name":"Context"}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.CreateBaseCustomFieldGroup(ctx, "p1", "Context")
				return err
			}},
		{"rename project group", http.MethodPatch, "/api/base-custom-field-groups/bg1", `{"name":"Scope"}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.UpdateBaseCustomFieldGroup(ctx, "bg1", "Scope")
				return err
			}},
		{"delete project group", http.MethodDelete, "/api/base-custom-field-groups/bg1", ``,
			func(ctx context.Context, c *Client) error { return c.DeleteBaseCustomFieldGroup(ctx, "bg1") }},
		{"create board group", http.MethodPost, "/api/boards/b1/custom-field-groups", `{"position":65536,"name":"Interview"}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.CreateBoardCustomFieldGroup(ctx, "b1", CreateCustomFieldGroupRequest{Position: 65536, Name: ptr("Interview")})
				return err
			}},
		{"create card group from a project group", http.MethodPost, "/api/cards/c1/custom-field-groups", `{"position":65536,"baseCustomFieldGroupId":"bg1"}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.CreateCardCustomFieldGroup(ctx, "c1", CreateCustomFieldGroupRequest{Position: 65536, BaseCustomFieldGroupID: ptr("bg1")})
				return err
			}},
		{"update group sends only set fields", http.MethodPatch, "/api/custom-field-groups/g1", `{"position":32768}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.UpdateCustomFieldGroup(ctx, "g1", UpdateCustomFieldGroupRequest{Position: Some(32768.0)})
				return err
			}},
		{"delete group", http.MethodDelete, "/api/custom-field-groups/g1", ``,
			func(ctx context.Context, c *Client) error { return c.DeleteCustomFieldGroup(ctx, "g1") }},
		{"create field in a project group", http.MethodPost, "/api/base-custom-field-groups/bg1/custom-fields",
			`{"position":65536,"name":"Servers affected","showOnFrontOfCard":false}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.CreateBaseCustomField(ctx, "bg1", CreateCustomFieldRequest{Position: 65536, Name: "Servers affected"})
				return err
			}},
		{"create field in a group", http.MethodPost, "/api/custom-field-groups/g1/custom-fields",
			`{"position":65536,"name":"Date","showOnFrontOfCard":true}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.CreateCustomField(ctx, "g1", CreateCustomFieldRequest{Position: 65536, Name: "Date", ShowOnFrontOfCard: true})
				return err
			}},
		{"update field sends only set fields", http.MethodPatch, "/api/custom-fields/f1", `{"name":"When","showOnFrontOfCard":false}`,
			func(ctx context.Context, c *Client) error {
				_, err := c.UpdateCustomField(ctx, "f1", UpdateCustomFieldRequest{Name: Some("When"), ShowOnFrontOfCard: Some(false)})
				return err
			}},
		{"delete field", http.MethodDelete, "/api/custom-fields/f1", ``,
			func(ctx context.Context, c *Client) error { return c.DeleteCustomField(ctx, "f1") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newTestClient(t, map[string]any{tt.method + " " + tt.path: item})

			require.NoError(t, tt.call(t.Context(), c))

			assert.Equal(t, tt.method, srv.Last().Method)
			assert.Equal(t, tt.path, srv.Last().Path)
			if tt.body == "" {
				assert.Empty(t, srv.Last().Body)
			} else {
				assert.JSONEq(t, tt.body, string(srv.Last().Body))
			}
		})
	}
}
