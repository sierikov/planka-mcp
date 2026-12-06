package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/service"
	"github.com/sierikov/planka-mcp/internal/unsplash"
)

// connectAs is connect with a client that announces capabilities.
func connectAs(t *testing.T, deps Deps, capabilities *mcp.ClientCapabilities) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := NewServer(deps, "test").Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{Capabilities: capabilities})
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// withApps announces MCP Apps with the panel's page type.
func withApps() *mcp.ClientCapabilities {
	c := &mcp.ClientCapabilities{}
	c.AddExtension(mcpAppsExtension, map[string]any{"mimeTypes": []string{mcpAppMIMEType}})
	return c
}

var hillsChoice = unsplash.Found{
	ID: "1Z2niiBPg5A", Description: "green hills", Image: "https://images.unsplash.com/photo-1?ixid=x&w=400", Color: "#26402b",
	Page: "https://unsplash.com/photos/1Z2niiBPg5A?utm", Photographer: "Jane Doe", Profile: "https://unsplash.com/@jane?utm",
}

func TestSearchBackgroundsOutput(t *testing.T) {
	projects := NewMockProjectService(t)
	projects.EXPECT().Backgrounds(mock.Anything, service.FindBackgrounds{Project: "Home", Search: "hills", Page: 2}).
		Return(&service.BackgroundChoices{
			ProjectID: "ph", Project: "Home",
			Current:   service.Background{Project: "Home", Type: "gradient", Gradient: "ocean-dive"},
			Gradients: []string{"old-lime", "ocean-dive"},
			Search:    "hills", Photos: []unsplash.Found{hillsChoice}, Page: 2, More: true,
		}, nil)
	session := connect(t, Deps{Projects: projects, PhotoSearch: true})

	res := call(t, session, "search_backgrounds", map[string]any{"project": "Home", "search": "hills", "page": 2})

	assert.JSONEq(t, `{"project":"Home","project_id":"ph","current":{"background":"gradient","gradient":"ocean-dive"},`+
		`"gradients":["old-lime","ocean-dive"],"search":"hills","page":2,"more":true,`+
		`"photos":[{"n":1,"description":"green hills","by":"Jane Doe",`+
		`"profile":"https://unsplash.com/@jane?utm","page":"https://unsplash.com/photos/1Z2niiBPg5A?utm",`+
		`"image":"https://images.unsplash.com/photo-1?ixid=x&w=400","color":"#26402b"}],`+
		`"panel":false,"hint":"more photos: call again with page 3"}`, resultText(t, res))
}

func TestSearchBackgroundsSaysWhenTheAppShowsPanels(t *testing.T) {
	choices := &service.BackgroundChoices{ProjectID: "ph", Project: "Home", Current: service.Background{Type: "none"}, Gradients: service.BackgroundGradients}
	for name, tc := range map[string]struct {
		capabilities *mcp.ClientCapabilities
		want         bool
	}{
		"no extensions": {nil, false},
		"MCP Apps":      {withApps(), true},
		"MCP Apps, no types": {func() *mcp.ClientCapabilities {
			c := &mcp.ClientCapabilities{}
			c.AddExtension(mcpAppsExtension, nil)
			return c
		}(), true},
		"MCP Apps, other types": {func() *mcp.ClientCapabilities {
			c := &mcp.ClientCapabilities{}
			c.AddExtension(mcpAppsExtension, map[string]any{"mimeTypes": []string{"text/html+skybridge"}})
			return c
		}(), false},
	} {
		t.Run(name, func(t *testing.T) {
			projects := NewMockProjectService(t)
			projects.EXPECT().Backgrounds(mock.Anything, mock.Anything).Return(choices, nil)
			res := call(t, connectAs(t, Deps{Projects: projects}, tc.capabilities), "search_backgrounds", map[string]any{"project": "Home"})

			var out struct {
				Panel bool `json:"panel"`
			}
			require.NoError(t, json.Unmarshal([]byte(resultText(t, res)), &out))
			assert.Equal(t, tc.want, out.Panel)
		})
	}
}

func TestSearchBackgroundsHints(t *testing.T) {
	for want, c := range map[string]service.BackgroundChoices{
		`no free landscape photos on Unsplash for "zzz": try other words`: {Search: "zzz", Page: 1},
		`no more free landscape photos on Unsplash for "zzz"`:             {Search: "zzz", Page: 4},
		"": {},
	} {
		assert.Equal(t, want, toBackgroundChoicesOut(&c, false).Hint)
	}
}

func TestSearchBackgroundsOffersSearchOnlyWithAKey(t *testing.T) {
	without := inputProps(t, connect(t, Deps{}))["search_backgrounds"]
	with := inputProps(t, connect(t, Deps{PhotoSearch: true}))["search_backgrounds"]

	assert.NotContains(t, without, "search")
	assert.NotContains(t, without, "page")
	assert.Contains(t, with, "search")
	assert.InDelta(t, 1.0, with["page"]["minimum"], 0)
	assert.Contains(t, findBackgroundsDescription(false), "need an Unsplash access key, which this server lacks")
	assert.NotContains(t, findBackgroundsDescription(false), "thumbnails")
	for _, photoSearch := range []bool{false, true} {
		assert.Contains(t, findBackgroundsDescription(photoSearch), backgroundPick)
	}
	assert.Contains(t, findBackgroundsDescription(true), "up to 12 a page")
	assert.Equal(t, unsplash.PerPage, 12, "the description says 12")
}

func TestSearchBackgroundsPassesOnErrors(t *testing.T) {
	projects := NewMockProjectService(t)
	projects.EXPECT().Backgrounds(mock.Anything, mock.Anything).Return(nil, unsplash.ErrNoKey)

	res := call(t, connect(t, Deps{Projects: projects}), "search_backgrounds", map[string]any{"project": "Home"})

	assert.True(t, res.IsError)
	assert.Contains(t, resultText(t, res), "UNSPLASH_ACCESS_KEY")
}

func TestSearchBackgroundsNamesThePanel(t *testing.T) {
	for _, photoSearch := range []bool{false, true} {
		res, err := connect(t, Deps{PhotoSearch: photoSearch}).ListTools(t.Context(), nil)
		require.NoError(t, err)
		for _, tool := range res.Tools {
			if tool.Name != "search_backgrounds" {
				assert.NotContains(t, tool.Meta, "ui", "%s shows no panel", tool.Name)
				continue
			}
			assert.Equal(t, map[string]any{"resourceUri": backgroundPanelURI}, tool.Meta["ui"])
			assert.Equal(t, backgroundPanelURI, tool.Meta["ui/resourceUri"])
			require.NotNil(t, tool.Annotations)
			assert.True(t, tool.Annotations.ReadOnlyHint)
			assert.Equal(t, photoSearch, *tool.Annotations.OpenWorldHint, "Unsplash is asked only with a key")
		}
	}
}

func TestBackgroundPanelResource(t *testing.T) {
	session := connect(t, Deps{})
	csp := map[string]any{"csp": map[string]any{"resourceDomains": []any{"https://images.unsplash.com"}}}

	list, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, list.Resources, 1)
	assert.Equal(t, backgroundPanelURI, list.Resources[0].URI)
	assert.Equal(t, "text/html;profile=mcp-app", list.Resources[0].MIMEType)
	assert.Equal(t, csp, list.Resources[0].Meta["ui"])

	read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: backgroundPanelURI})
	require.NoError(t, err)
	require.Len(t, read.Contents, 1)
	page := read.Contents[0]
	assert.Equal(t, "text/html;profile=mcp-app", page.MIMEType)
	assert.Equal(t, csp, page.Meta["ui"], "hosts read the policy from the page they load")
	assert.True(t, strings.HasPrefix(page.Text, "<!DOCTYPE html>"))
}

// TestBackgroundPanelKnowsEveryGradient: the panel draws each gradient by
// name, so a gradient added to service.BackgroundGradients needs its colours
// there too.
func TestBackgroundPanelKnowsEveryGradient(t *testing.T) {
	for _, name := range service.BackgroundGradients {
		assert.Contains(t, backgroundPanelHTML, `"`+name+`": "`, name)
	}
	assert.Equal(t, len(service.BackgroundGradients), strings.Count(backgroundPanelHTML, `-gradient(`), "one gradient each, no strays")
}

// TestBackgroundPanelLoadsNothing: the panel is one file, and its only
// outside images are Unsplash's.
func TestBackgroundPanelLoadsNothing(t *testing.T) {
	for _, forbidden := range []string{"<script src", "<link", "@import", "fetch(", "XMLHttpRequest", "innerHTML", "eval("} {
		assert.NotContains(t, backgroundPanelHTML, forbidden)
	}
}

// sizeBackgroundDeps answers search_backgrounds with a full page of photos
// whose descriptions and names are as long as Unsplash's text can be here.
func sizeBackgroundDeps(t *testing.T) Deps {
	t.Helper()
	photos := make([]unsplash.Found, unsplash.PerPage)
	for i := range photos {
		photos[i] = unsplash.Found{
			ID: "1Z2niiBPg5A", Description: strings.Repeat("d", 120), Color: "#26402b",
			Image:        "https://images.unsplash.com/photo-1470071459604-3b5ec3a7fe05?crop=entropy&cs=tinysrgb&fit=max&fm=jpg&ixid=M3w4NDQ1NjB8MHwxfHNlYXJjaHwxfHxoaWxsc3xlbnwwfDB8fHwxNzY0OTU5NjAwfDA&ixlib=rb-4.1.0&q=80&w=400",
			Page:         "https://unsplash.com/photos/1Z2niiBPg5A?utm_source=planka-mcp&utm_medium=referral",
			Photographer: strings.Repeat("n", 80),
			Profile:      "https://unsplash.com/@" + strings.Repeat("u", 30) + "?utm_source=planka-mcp&utm_medium=referral",
		}
	}
	projects := NewMockProjectService(t)
	projects.EXPECT().Backgrounds(mock.Anything, mock.Anything).Return(&service.BackgroundChoices{
		ProjectID: "1917162858844521763", Project: strings.Repeat("p", 128), Current: service.Background{Type: "none"},
		Gradients: service.BackgroundGradients, Search: strings.Repeat("s", 200), Photos: photos, Page: 1, More: true,
	}, nil)
	return Deps{Projects: projects, PhotoSearch: true}
}
