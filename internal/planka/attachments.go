package planka

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
)

// FileUpload is a file to attach to a card. Name is the attachment's title,
// Filename the name the file is stored and downloaded under. Planka works out
// the file's type from its content; ContentType is only a hint.
type FileUpload struct {
	Name, Filename, ContentType string
	Data                        []byte
}

// CreateFileAttachment uploads a file to a card. Planka makes thumbnails of an
// image, and makes it the card's cover when the card has none.
func (c *Client) CreateFileAttachment(ctx context.Context, cardID string, f FileUpload) (*Attachment, error) {
	body, err := multipartFile(f)
	if err != nil {
		return nil, err
	}
	return send[Attachment](ctx, c, http.MethodPost, "/api/cards/"+pathParam(cardID)+"/attachments", body)
}

// CreateLinkAttachment attaches a link to a card.
func (c *Client) CreateLinkAttachment(ctx context.Context, cardID, name, link string) (*Attachment, error) {
	body := map[string]string{"type": AttachmentLink, "name": name, "url": link}
	return send[Attachment](ctx, c, http.MethodPost, "/api/cards/"+pathParam(cardID)+"/attachments", body)
}

// UpdateAttachment renames an attachment.
func (c *Client) UpdateAttachment(ctx context.Context, id, name string) (*Attachment, error) {
	body := map[string]string{"name": name}
	return send[Attachment](ctx, c, http.MethodPatch, "/api/attachments/"+pathParam(id), body)
}

// DeleteAttachment deletes an attachment, and its file. Planka removes the
// card's cover when it was this attachment.
func (c *Client) DeleteAttachment(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/attachments/"+pathParam(id), nil, nil, nil)
}

// multipartFile is the form Planka takes a file in.
func multipartFile(f FileUpload) (rawBody, error) {
	body, err := multipartForm([][2]string{{"type", AttachmentFile}, {"name", f.Name}}, &f)
	body.upload = true
	return body, err
}

// multipartForm builds a multipart form of fields and, when file is not nil,
// a "file" part. The text fields go first: Planka reads the form as a stream
// and does not wait for fields that come after the file.
func multipartForm(fields [][2]string, file *FileUpload) (rawBody, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, field := range fields {
		if err := w.WriteField(field[0], field[1]); err != nil {
			return rawBody{}, err
		}
	}
	if file != nil {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", multipart.FileContentDisposition("file", file.Filename))
		h.Set("Content-Type", cmp.Or(file.ContentType, "application/octet-stream"))
		part, err := w.CreatePart(h)
		if err != nil {
			return rawBody{}, err
		}
		if _, err := part.Write(file.Data); err != nil {
			return rawBody{}, err
		}
	}
	if err := w.Close(); err != nil {
		return rawBody{}, err
	}
	return rawBody{contentType: w.FormDataContentType(), data: buf.Bytes()}, nil
}

// FileContent is the content of a file attachment, with the type Planka gave
// it.
type FileContent struct {
	Data        []byte
	ContentType string
}

// FileTooLargeError is a file larger than DownloadAttachment reads.
type FileTooLargeError struct {
	Limit int64
}

func (e *FileTooLargeError) Error() string {
	return fmt.Sprintf("the file is larger than %d MB", e.Limit>>20)
}

// DownloadAttachment reads the file of the attachment id, at most limit bytes:
// a larger file is a *FileTooLargeError. fileURL is the download address
// Planka gave for it; only its path from /attachments/ on is used, under the
// client's own base URL, so the credential goes nowhere else. Planka takes a
// login session's token for files only as its accessToken cookie.
func (c *Client) DownloadAttachment(ctx context.Context, id, fileURL string, limit int64) (*FileContent, error) {
	path, err := attachmentPath(id, fileURL)
	if err != nil {
		return nil, err
	}
	var file *FileContent
	err = c.authorized(ctx, func(cred credential) error {
		file, err = c.fetch(ctx, cred, path, limit)
		return err
	})
	return file, err
}

// attachmentPath is the path of the attachment id's file, from fileURL, its
// download address.
func attachmentPath(id, fileURL string) (string, error) {
	u, err := url.Parse(fileURL)
	marker := "/attachments/" + pathParam(id) + "/download/"
	if err == nil {
		p := u.EscapedPath()
		if i := strings.Index(p, marker); i >= 0 && !strings.Contains(p[i+len(marker):], "/") && len(p) > i+len(marker) {
			return p[i:], nil
		}
	}
	return "", fmt.Errorf("attachment %s has no download address Planka could serve", id)
}

// fetch reads the file at path with cred, at most limit bytes.
func (c *Client) fetch(ctx context.Context, cred credential, path string, limit int64) (*FileContent, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if cred.session {
		req.AddCookie(&http.Cookie{Name: "accessToken", Value: strings.TrimPrefix(cred.value, "Bearer ")}) //nolint:gosec // G124: sent with a request; Secure and HttpOnly are for cookies a server sets
	} else {
		req.Header.Set(cred.header, cred.value)
	}
	resp, err := c.uploadClient.Do(req) // a large file may take long
	if err != nil {
		return nil, c.unreachable(fmt.Errorf("request failed: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest:
		return nil, c.redirected(req, resp)
	case resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, &APIError{Status: resp.StatusCode, Body: truncate(string(body))}
	case resp.ContentLength > limit:
		return nil, &FileTooLargeError{Limit: limit}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, c.unreachable(fmt.Errorf("reading the file: %w", err))
	}
	if int64(len(data)) > limit {
		return nil, &FileTooLargeError{Limit: limit}
	}
	return &FileContent{Data: data, ContentType: resp.Header.Get("Content-Type")}, nil
}
