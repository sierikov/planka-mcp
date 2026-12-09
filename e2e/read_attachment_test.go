//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// attachmentContent is what read_attachment returns.
type attachmentContent struct {
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	URL        string `json:"url"`
	MIMEType   string `json:"mime_type"`
	TotalChars int    `json:"total_chars"`
	NextOffset int    `json:"next_offset"`
}

// TestReadAttachment uploads a text file, a PDF and an image and attaches a
// link on a real Planka, then reads each back with read_attachment: with an API
// key, with a password login (whose token Planka takes for files only as a
// cookie) and over HTTP.
func TestReadAttachment(t *testing.T) {
	p, b := newFlowBoard(t)
	s := connectStdio(t, env.key)
	card := p.newCard(t, b, "Open", "Read my files")
	dir := t.TempDir()
	pdf := []byte("%PDF-1.4\n% read_attachment passes a PDF on as it is, so any bytes will do\n")
	for name, data := range map[string][]byte{
		"notes ü.md": []byte("# Notes\n\nPaid on time.\n"),
		"cv.pdf":     pdf,
		"photo.png":  pngImage(t),
	} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		callInto[attachment](t, s, "add_attachment", map[string]any{"card": card, "path": path})
	}
	callInto[attachment](t, s, "add_attachment", map[string]any{"card": card, "url": "http://127.0.0.1:1/wiki/docs", "name": "Docs"})
	read := func(s *mcp.ClientSession, name string) attachmentContent {
		t.Helper()
		return callInto[attachmentContent](t, s, "read_attachment", map[string]any{"card": card, "attachment": name})
	}

	text := read(s, "notes ü.md")
	assert.Equal(t, attachmentContent{Kind: "text", Text: "# Notes\n\nPaid on time.\n", TotalChars: 23}, text)
	link := read(s, "docs")
	assert.Equal(t, "link", link.Kind)
	assert.Equal(t, "http://127.0.0.1:1/wiki/docs", link.URL)

	raw := func(name string) *mcp.CallToolResult {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
		defer cancel()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "read_attachment", Arguments: map[string]any{"card": card, "attachment": name}})
		require.NoError(t, err)
		require.False(t, res.IsError)
		require.Len(t, res.Content, 2)
		return res
	}
	img, ok := raw("photo.png").Content[0].(*mcp.ImageContent)
	require.True(t, ok, "the image comes first")
	assert.Equal(t, "image/png", img.MIMEType)
	assert.Equal(t, pngImage(t), img.Data)
	res := raw("cv.pdf")
	file, ok := res.Content[0].(*mcp.EmbeddedResource)
	require.True(t, ok, "the PDF comes first, as it is")
	assert.Equal(t, "application/pdf", file.Resource.MIMEType)
	assert.Equal(t, pdf, file.Resource.Blob)
	assert.Contains(t, file.Resource.URI, "/download/cv.pdf")
	var about attachmentContent
	require.NoError(t, json.Unmarshal([]byte(res.Content[1].(*mcp.TextContent).Text), &about))
	assert.Equal(t, attachmentContent{Kind: "file", MIMEType: "application/pdf"}, attachmentContent{Kind: about.Kind, MIMEType: about.MIMEType})

	userID, username, password := p.newLoginUser(t, unique(t))
	p.addMember(t, b, userID)
	p.acceptTerms(t, username, password)
	assert.Equal(t, text, read(connectStdioLogin(t, username, password), "notes ü.md"), "a password login reads files too")
	assert.Equal(t, text, read(connectHTTP(t, startHTTPServer(t), env.key), "notes ü.md"), "and so does the shared server")
}
