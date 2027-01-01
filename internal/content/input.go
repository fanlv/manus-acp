// Package content translates between ACP content blocks and Manus messages.
package content

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

type Files struct {
	AllowFileLinks bool
	FileLinkRoot   string
}

func (files Files) Message(ctx context.Context, api *manus.Client, cwd string, blocks []acp.ContentBlock) (manus.Message, error) {
	var msg manus.Message
	for _, b := range blocks {
		var part manus.Part
		var err error
		switch {
		case b.Text != nil:
			if strings.TrimSpace(b.Text.Text) == "" {
				continue
			}
			part = manus.Part{Type: "text", Text: b.Text.Text}
		case b.Image != nil:
			part, err = inline("file", "image", b.Image.Data, b.Image.MimeType)
		case b.Audio != nil:
			part, err = inline("voice", "audio", b.Audio.Data, b.Audio.MimeType)
		case b.Resource != nil && b.Resource.Resource.TextResourceContents != nil:
			r := b.Resource.Resource.TextResourceContents
			part, err = inlineText(filename(r.Uri), r.Text, value(r.MimeType, "text/plain"))
		case b.Resource != nil && b.Resource.Resource.BlobResourceContents != nil:
			r := b.Resource.Resource.BlobResourceContents
			part, err = inline("file", filename(r.Uri), r.Blob, value(r.MimeType, "application/octet-stream"))
		case b.ResourceLink != nil:
			part, err = files.link(ctx, api, cwd, b.ResourceLink)
		default:
			err = errors.New("unsupported ACP content block")
		}
		if err != nil {
			return msg, err
		}
		msg.Content = append(msg.Content, part)
	}
	if len(msg.Content) == 0 {
		return msg, acp.NewInvalidParams("prompt requires text or an attachment")
	}
	return msg, nil
}

func value(s *string, fallback string) string {
	if s == nil || *s == "" {
		return fallback
	}
	return *s
}

func filename(uri string) string {
	if u, err := url.Parse(uri); err == nil {
		if name := path.Base(u.Path); name != "." && name != "/" && name != ".." {
			return name
		}
	}
	return "attachment"
}

const inlineLimit = 20 << 20

func inlineText(name, text, media string) (manus.Part, error) {
	// Check the original bytes before allocating the larger base64 representation.
	if len(text) == 0 || len(text) > inlineLimit {
		return manus.Part{}, errors.New("embedded text must be nonempty and at most 20 MiB")
	}
	part, err := inlinePart("file", name, media)
	if err != nil {
		return manus.Part{}, err
	}
	var data strings.Builder
	data.Grow(len(part.FileData) + base64.StdEncoding.EncodedLen(len(text)))
	data.WriteString(part.FileData)
	enc := base64.NewEncoder(base64.StdEncoding, &data)
	// strings.Builder writes always succeed.
	_, _ = enc.Write([]byte(text))
	_ = enc.Close()
	part.FileData = data.String()
	return part, nil
}

func inline(kind, name, data, media string) (manus.Part, error) {
	if len(data) > base64.StdEncoding.EncodedLen(inlineLimit) {
		return manus.Part{}, errors.New("inline files are limited to 20 MiB")
	}
	if !validBase64(data) {
		return manus.Part{}, errors.New("invalid or empty base64 attachment, maximum 20 MiB")
	}
	part, err := inlinePart(kind, name, media)
	if err != nil {
		return manus.Part{}, err
	}
	part.FileData += data
	return part, nil
}

// Validate in complete base64 blocks without allocating a decoded copy of
// every attachment. As in DecodeString, ignore CR/LF and only pad at the end.
func validBase64(data string) bool {
	data = strings.ReplaceAll(strings.ReplaceAll(data, "\r", ""), "\n", "")
	const chunk = 16 << 10
	var buf [chunk / 4 * 3]byte
	total := 0
	for len(data) > 0 {
		n := min(chunk, len(data))
		size, err := base64.StdEncoding.Decode(buf[:], []byte(data[:n]))
		if err != nil || (n < len(data) && size != len(buf)) {
			return false
		}
		total += size
		data = data[n:]
	}
	return total > 0 && total <= inlineLimit
}

func inlinePart(kind, name, media string) (manus.Part, error) {
	mediaType, _, err := mime.ParseMediaType(media)
	if err != nil || !strings.Contains(mediaType, "/") {
		return manus.Part{}, fmt.Errorf("invalid MIME type %q", media)
	}
	if path.Ext(name) == "" {
		if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
			name += exts[0]
		} else {
			name += ".bin"
		}
	}
	return manus.Part{Type: kind, Filename: name, MIMEType: mediaType, FileData: "data:" + mediaType + ";base64,"}, nil
}

func (files Files) link(ctx context.Context, api *manus.Client, cwd string, r *acp.ContentBlockResourceLink) (manus.Part, error) {
	u, err := url.Parse(r.Uri)
	if err != nil || u.User != nil {
		return manus.Part{}, errors.New("invalid resource link")
	}
	if u.Scheme == "https" && u.Hostname() != "" {
		return manus.Part{Type: "file", FileURL: r.Uri, Filename: filename(r.Uri), MIMEType: value(r.MimeType, "")}, nil
	}
	if u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
		return manus.Part{}, errors.New("expected an HTTPS or local file URI")
	}
	dir := files.FileLinkRoot
	if dir == "" {
		if !files.AllowFileLinks {
			return manus.Part{}, errors.New("local file links disabled, embed the resource or configure a file link root")
		}
		dir = cwd
	}
	name := filepath.FromSlash(u.Path)
	if len(name) > 3 && name[0] == '\\' && name[2] == ':' {
		name = name[1:]
	} // Windows file:///C:/...
	rel, err := filepath.Rel(dir, name)
	if err != nil || !filepath.IsLocal(rel) {
		return manus.Part{}, errors.New("attachment outside the allowed directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return manus.Part{}, err
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil {
		return manus.Part{}, err
	}
	if !info.Mode().IsRegular() {
		return manus.Part{}, errors.New("attachment must be a regular file")
	}
	f, err := root.Open(rel)
	if err != nil {
		return manus.Part{}, err
	}
	defer f.Close()
	// Read the size from the file we actually opened.
	opened, err := f.Stat()
	if err != nil {
		return manus.Part{}, err
	}
	if !os.SameFile(info, opened) {
		return manus.Part{}, errors.New("attachment changed while opening it")
	}
	// Staged files have generated disk names. Use the display name only
	// for the upload record, never to open a local file.
	display := r.Name
	if strings.TrimSpace(display) == "" || display == "." || display == ".." || strings.ContainsAny(display, "/\\\x00\r\n") {
		display = filepath.Base(rel)
	}
	return api.Upload(ctx, display, f, opened.Size())
}
