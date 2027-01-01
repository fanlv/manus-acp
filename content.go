package manusacp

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

func (a *Agent) message(ctx context.Context, cwd string, blocks []acp.ContentBlock) (manus.Message, error) {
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
			part, err = inline("file", filename(r.Uri), base64.StdEncoding.EncodeToString([]byte(r.Text)), value(r.MimeType, "text/plain"))
		case b.Resource != nil && b.Resource.Resource.BlobResourceContents != nil:
			r := b.Resource.Resource.BlobResourceContents
			part, err = inline("file", filename(r.Uri), r.Blob, value(r.MimeType, "application/octet-stream"))
		case b.ResourceLink != nil:
			part, err = a.link(ctx, cwd, b.ResourceLink)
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

func inline(kind, name, data, media string) (manus.Part, error) {
	mediaType, _, err := mime.ParseMediaType(media)
	if err != nil || !strings.Contains(mediaType, "/") {
		return manus.Part{}, fmt.Errorf("invalid MIME type %q", media)
	}
	const limit = 20 << 20
	if len(data) > base64.StdEncoding.EncodedLen(limit) {
		return manus.Part{}, errors.New("inline files are limited to 20 MiB")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 || len(raw) > limit {
		return manus.Part{}, errors.New("invalid or empty base64 attachment, maximum 20 MiB")
	}
	if path.Ext(name) == "" {
		if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
			name += exts[0]
		} else {
			name += ".bin"
		}
	}
	return manus.Part{Type: kind, Filename: name, MIMEType: mediaType, FileData: "data:" + mediaType + ";base64," + data}, nil
}

func (a *Agent) link(ctx context.Context, cwd string, r *acp.ContentBlockResourceLink) (manus.Part, error) {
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
	dir := a.fileLinkRoot
	if dir == "" {
		if !a.allowFileLinks {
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
	// Staged files have generated disk names. Use the display name only
	// for the upload record, never to open a local file.
	display := r.Name
	if strings.TrimSpace(display) == "" || display == "." || display == ".." || strings.ContainsAny(display, "/\\\x00\r\n") {
		display = filepath.Base(rel)
	}
	return a.api.Upload(ctx, display, f, info.Size())
}
