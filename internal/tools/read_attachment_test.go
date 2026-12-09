package tools

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/service"
)

func TestReadAttachmentOutput(t *testing.T) {
	for name, tc := range map[string]struct {
		content service.AttachmentContent
		want    string
	}{
		"text part": {
			content: service.AttachmentContent{Attachment: service.Attachment{ID: "a1", Name: "notes.md"}, Kind: service.ContentText,
				Text: "second part", Total: 20011},
			want: `{"id":"a1","name":"notes.md","kind":"text","total_chars":20011,"text":"second part"}`,
		},
		"text with more to read": {
			content: service.AttachmentContent{Attachment: service.Attachment{ID: "a2", Name: "log.txt"}, Kind: service.ContentText,
				Text: "Jane <Example> & Co", Total: 30000, Next: 20000},
			want: `{"id":"a2","name":"log.txt","kind":"text","total_chars":30000,"text":"Jane <Example> & Co","next_offset":20000}`,
		},
		"link": {
			content: service.AttachmentContent{Attachment: service.Attachment{ID: "a4", Name: "Docs", URL: "https://example.com/docs"}, Kind: service.ContentLink},
			want:    `{"id":"a4","name":"Docs","kind":"link","url":"https://example.com/docs","note":"` + linkNote + `"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			attachments := NewMockAttachmentService(t)
			attachments.EXPECT().Read(mock.Anything, service.CardRef{Ref: "c1", Board: "B"}, "x", 7).Return(&tc.content, nil)

			res := call(t, connect(t, Deps{Attachments: attachments}), "read_attachment", map[string]any{
				"card": "c1", "board": "B", "attachment": "x", "offset": 7,
			})

			assert.False(t, res.IsError, resultText(t, res))
			assert.JSONEq(t, tc.want, resultText(t, res))
		})
	}
}

func TestReadAttachmentReturnsAnImageToLookAt(t *testing.T) {
	attachments := NewMockAttachmentService(t)
	attachments.EXPECT().Read(mock.Anything, mock.Anything, "photo.png", 0).Return(&service.AttachmentContent{
		Attachment: service.Attachment{ID: "a1", Name: "photo.png"}, Kind: service.ContentImage,
		Data: []byte("PNG-bytes"), MIMEType: "image/png",
	}, nil)

	res := call(t, connect(t, Deps{Attachments: attachments}), "read_attachment", map[string]any{"card": "c1", "attachment": "photo.png"})

	require.False(t, res.IsError)
	require.Len(t, res.Content, 2)
	img, ok := res.Content[0].(*mcp.ImageContent)
	require.True(t, ok, "first comes the image, as %T", res.Content[0])
	assert.Equal(t, "image/png", img.MIMEType)
	assert.Equal(t, []byte("PNG-bytes"), img.Data)
	text, ok := res.Content[1].(*mcp.TextContent)
	require.True(t, ok)
	assert.JSONEq(t, `{"id":"a1","name":"photo.png","kind":"image"}`, text.Text)
}

func TestReadAttachmentGivesAnyOtherFileAsItIs(t *testing.T) {
	attachments := NewMockAttachmentService(t)
	attachments.EXPECT().Read(mock.Anything, mock.Anything, "cv.pdf", 0).Return(&service.AttachmentContent{
		Attachment: service.Attachment{ID: "a1", Name: "cv.pdf", URL: "https://planka.example.com/attachments/a1/download/cv.pdf"},
		Kind:       service.ContentFile, Data: []byte("%PDF-1.7"), MIMEType: "application/pdf",
	}, nil)

	res := call(t, connect(t, Deps{Attachments: attachments}), "read_attachment", map[string]any{"card": "c1", "attachment": "cv.pdf"})

	require.False(t, res.IsError)
	require.Len(t, res.Content, 2)
	file, ok := res.Content[0].(*mcp.EmbeddedResource)
	require.True(t, ok, "first comes the file, as %T", res.Content[0])
	assert.Equal(t, &mcp.ResourceContents{URI: "https://planka.example.com/attachments/a1/download/cv.pdf", MIMEType: "application/pdf", Blob: []byte("%PDF-1.7")}, file.Resource)
	text, ok := res.Content[1].(*mcp.TextContent)
	require.True(t, ok)
	assert.JSONEq(t, `{"id":"a1","name":"cv.pdf","kind":"file","mime_type":"application/pdf","note":"`+fileNote+`"}`, text.Text)
}

func TestReadAttachmentErrorIsAToolResult(t *testing.T) {
	attachments := NewMockAttachmentService(t)
	attachments.EXPECT().Read(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, &service.UnknownNameError{Kind: "attachment", Name: "cv.pdf", Scope: `card "Alpha"`, Valid: []string{"notes.md"}})

	res := call(t, connect(t, Deps{Attachments: attachments}), "read_attachment", map[string]any{"card": "c1", "attachment": "cv.pdf"})

	assert.True(t, res.IsError)
	assert.Equal(t, `no attachment "cv.pdf" on card "Alpha"; valid attachments: notes.md`, resultText(t, res))
}
