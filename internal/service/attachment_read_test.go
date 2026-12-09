package service

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/planka"
)

// onePixelPNG is a valid 1×1 PNG.
var onePixelPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")

// serveAlpha serves the reads that find card c1, Alpha on board B1, with the
// attachment at, as often as they come.
func (f *attachmentsFixture) serveAlpha(at planka.Attachment) {
	f.projects.EXPECT().Projects(mock.Anything).Return(synthProjects(), nil)
	f.planka.EXPECT().Board(mock.Anything, "b1").Return(writeBoard(), nil)
	f.planka.EXPECT().Card(mock.Anything, "c1").Return(withAttachments("", at), nil)
}

// readFixture serves card c1 with the attachment at and, unless file is nil,
// at's file.
func readFixture(t *testing.T, at planka.Attachment, file *planka.FileContent) *attachmentsFixture {
	t.Helper()
	f := newAttachmentsFixture(t)
	f.serveAlpha(at)
	if file != nil {
		f.api.EXPECT().DownloadAttachment(mock.Anything, at.ID, at.Data.URL, int64(maxAttachmentRead)).Return(file, nil).Once()
	}
	return f
}

func TestReadAttachmentText(t *testing.T) {
	f := readFixture(t, fileAttachment("a1", "notes.md", false),
		&planka.FileContent{Data: []byte("\uFEFF# Notes\n\nÜmlauts stay."), ContentType: "text/markdown"})

	got, err := f.attachments.Read(t.Context(), alphaRef, "Notes.md", 0)

	require.NoError(t, err)
	assert.Equal(t, ContentText, got.Kind)
	assert.Equal(t, "# Notes\n\nÜmlauts stay.", got.Text, "the byte order mark is dropped")
	assert.Equal(t, 22, got.Total)
	assert.Zero(t, got.Next)
	assert.Equal(t, "a1", got.ID)
}

func TestReadAttachmentPagesThroughALongText(t *testing.T) {
	long := strings.Repeat("é", AttachmentChars+5)
	f := newAttachmentsFixture(t)
	f.serveAlpha(fileAttachment("a1", "long.txt", false))
	f.api.EXPECT().DownloadAttachment(mock.Anything, "a1", mock.Anything, mock.Anything).
		Return(&planka.FileContent{Data: []byte(long), ContentType: "text/plain"}, nil)

	first, err := f.attachments.Read(t.Context(), alphaRef, "long.txt", 0)
	require.NoError(t, err)
	assert.Len(t, []rune(first.Text), AttachmentChars, "cut by characters, not bytes")
	assert.Equal(t, AttachmentChars, first.Next)
	assert.Equal(t, AttachmentChars+5, first.Total)

	rest, err := f.attachments.Read(t.Context(), alphaRef, "long.txt", first.Next)
	require.NoError(t, err)
	assert.Equal(t, "ééééé", rest.Text)
	assert.Zero(t, rest.Next)

	_, err = f.attachments.Read(t.Context(), alphaRef, "long.txt", AttachmentChars+6)
	assert.ErrorContains(t, err, "past the end")
}

func TestReadAttachmentGivesOtherFilesAsTheyAre(t *testing.T) {
	bigPNG := append(bytes.Clone(onePixelPNG), make([]byte, maxImageBytes)...)
	for name, tc := range map[string]struct {
		file     planka.FileContent
		wantType string
	}{
		"PDF":                {planka.FileContent{Data: []byte("%PDF-1.7 a scan or a text"), ContentType: "application/pdf"}, "application/pdf"},
		"Word":               {planka.FileContent{Data: []byte("PK\x03\x04 zip bytes"), ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		"text not in UTF-8":  {planka.FileContent{Data: []byte("caf\xe9"), ContentType: "text/plain"}, "text/plain"},
		"image too large":    {planka.FileContent{Data: bigPNG}, "image/png"},
		"type left to sniff": {planka.FileContent{Data: []byte("%PDF-1.7"), ContentType: "application/octet-stream"}, "application/pdf"},
	} {
		t.Run(name, func(t *testing.T) {
			f := readFixture(t, fileAttachment("a1", "file", false), &tc.file)

			got, err := f.attachments.Read(t.Context(), alphaRef, "file", 0)

			require.NoError(t, err)
			assert.Equal(t, ContentFile, got.Kind)
			assert.Equal(t, tc.wantType, got.MIMEType)
			assert.Equal(t, tc.file.Data, got.Data)
			assert.Empty(t, got.Text)
		})
	}
}

func TestReadAttachmentImage(t *testing.T) {
	// Planka's type is a hint only: the content decides.
	f := readFixture(t, fileAttachment("a1", "photo", true), &planka.FileContent{Data: onePixelPNG, ContentType: "application/octet-stream"})

	got, err := f.attachments.Read(t.Context(), alphaRef, "photo", 0)

	require.NoError(t, err)
	assert.Equal(t, ContentImage, got.Kind)
	assert.Equal(t, "image/png", got.MIMEType)
	assert.Equal(t, onePixelPNG, got.Data)
}

func TestReadAttachmentLinkIsNotOpened(t *testing.T) {
	f := readFixture(t, linkAttachment("a2", "Docs", "https://example.com/docs"), nil) // no download is expected

	got, err := f.attachments.Read(t.Context(), alphaRef, "Docs", 0)

	require.NoError(t, err)
	assert.Equal(t, ContentLink, got.Kind)
	assert.Equal(t, "https://example.com/docs", got.URL)
}

func TestReadAttachmentRefusals(t *testing.T) {
	big := fileAttachment("a1", "huge.zip", false)
	big.Data.Size = "30000000"
	for name, tc := range map[string]struct {
		at   planka.Attachment
		file *planka.FileContent
		err  error
		want string
	}{
		"too large by size": {at: big, want: `"huge.zip" is larger than the 20 MB`},
		"too large to fetch": {at: fileAttachment("a1", "grown.bin", false), err: &planka.FileTooLargeError{Limit: maxAttachmentRead},
			want: `"grown.bin" is larger than the 20 MB`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAttachmentsFixture(t)
			f.serveAlpha(tc.at)
			if tc.file != nil || tc.err != nil {
				f.api.EXPECT().DownloadAttachment(mock.Anything, "a1", mock.Anything, mock.Anything).Return(tc.file, tc.err).Once()
			}

			_, err := f.attachments.Read(t.Context(), alphaRef, tc.at.Name, 0)

			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestReadAttachmentUnknownName(t *testing.T) {
	f := readFixture(t, fileAttachment("a1", "notes.md", false), nil)

	_, err := f.attachments.Read(t.Context(), alphaRef, "cv.pdf", 0)

	var unknown *UnknownNameError
	require.ErrorAs(t, err, &unknown)
	assert.Equal(t, []string{"notes.md"}, unknown.Valid)
}
