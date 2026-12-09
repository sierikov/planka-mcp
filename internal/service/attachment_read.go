package service

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/sierikov/planka-mcp/internal/planka"
)

const (
	// maxAttachmentRead is the largest file ReadAttachment downloads.
	maxAttachmentRead = 20 << 20
	// maxImageBytes is the largest image returned to be looked at: in base64 it
	// stays under 5 MB, the most a model takes in one image. A larger one comes
	// as a file.
	maxImageBytes = 3_750_000
	// AttachmentChars is how many characters of a text one read returns.
	AttachmentChars = 20_000
)

// The kinds of content ReadAttachment returns.
const (
	ContentText  = "text"
	ContentImage = "image"
	ContentFile  = "file"
	ContentLink  = "link"
)

// AttachmentContent is what an attachment holds. Kind says which fields are
// set: for text, Text is the part from the offset asked for on, Total the whole text's length
// in characters and Next where the following part starts (0 at the end). For
// image and file, Data and MIMEType: an image to look at, or the file as it is,
// for the client to open. For link, nothing more: its URL is all there is.
type AttachmentContent struct {
	Attachment
	Kind        string
	Text        string
	Next, Total int
	Data        []byte
	MIMEType    string
}

// imageTypes are the image formats a model can look at.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// textTypes are the media types, besides text/*, read as text when they are
// valid UTF-8.
var textTypes = map[string]bool{
	"application/json": true, "application/xml": true, "application/yaml": true, "application/x-yaml": true,
	"application/toml": true, "application/javascript": true, "application/x-sh": true, "application/sql": true,
}

// Read returns what the attachment (exact name or ID) on a card holds: a text
// file's text, an image, any other file as it is, or a link's URL, which is not
// opened. Texts come AttachmentChars characters at a time, from offset on.
// Files over 20 MB are refused.
func (a *Attachments) Read(ctx context.Context, ref CardRef, attachment string, offset int) (*AttachmentContent, error) {
	if offset < 0 {
		return nil, errors.New("offset cannot be negative")
	}
	id, _, err := a.cards.resolveID(ctx, ref)
	if err != nil {
		return nil, err
	}
	cr, err := a.cards.cards.Card(ctx, id)
	if err != nil {
		return nil, notFound("card", id, err)
	}
	target, err := exactAttachment(cr, attachment)
	if err != nil {
		return nil, err
	}
	out := &AttachmentContent{Attachment: toAttachment(target, deref(cr.Item.CoverAttachmentID))}
	if target.Type != planka.AttachmentFile {
		out.Kind = ContentLink
		return out, nil
	}
	if out.Size > maxAttachmentRead {
		return nil, tooLargeToRead(out.Name)
	}
	file, err := a.api.DownloadAttachment(ctx, target.ID, target.Data.URL, maxAttachmentRead)
	var tooLarge *planka.FileTooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return nil, tooLargeToRead(out.Name)
	case err != nil:
		return nil, fmt.Errorf("reading the file of %q failed: %w", out.Name, err)
	}
	if err := out.fill(file, offset); err != nil {
		return nil, err
	}
	return out, nil
}

func tooLargeToRead(name string) error {
	return fmt.Errorf("%q is larger than the %d MB read_attachment reads: open it in Planka", name, maxAttachmentRead>>20)
}

// fill sets out from the file's content, by what the content turns out to be:
// text to read, an image to look at, or else the file as it is.
func (out *AttachmentContent) fill(file *planka.FileContent, offset int) error {
	sniffed, _, _ := mime.ParseMediaType(http.DetectContentType(file.Data))
	declared, _, _ := mime.ParseMediaType(file.ContentType)
	switch {
	case imageTypes[sniffed] && len(file.Data) <= maxImageBytes:
		out.Kind, out.Data, out.MIMEType = ContentImage, file.Data, sniffed
		return nil
	case isText(sniffed, declared, file.Data):
		out.Kind = ContentText
		return out.page(strings.TrimPrefix(string(file.Data), "\uFEFF"), offset)
	}
	out.Kind, out.Data, out.MIMEType = ContentFile, file.Data, declared
	if declared == "" || declared == "application/octet-stream" {
		out.MIMEType = sniffed
	}
	return nil
}

// isText reports whether data, sniffed and declared as these media types, is
// text to read.
func isText(sniffed, declared string, data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	return strings.HasPrefix(sniffed, "text/") || strings.HasPrefix(declared, "text/") || textTypes[declared] ||
		strings.HasSuffix(declared, "+json") || strings.HasSuffix(declared, "+xml")
}

// page sets the part of text from offset on, AttachmentChars characters at most.
func (out *AttachmentContent) page(text string, offset int) error {
	runes := []rune(text)
	if offset > len(runes) {
		return fmt.Errorf("offset %d is past the end: the text of %q has %d characters", offset, out.Name, len(runes))
	}
	end := min(offset+AttachmentChars, len(runes))
	out.Text, out.Total = string(runes[offset:end]), len(runes)
	if end < len(runes) {
		out.Next = end
	}
	return nil
}
