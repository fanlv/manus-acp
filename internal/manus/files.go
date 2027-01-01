package manus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

func (c *Client) Upload(ctx context.Context, filename string, r io.Reader, size int64) (Part, error) {
	if size < 0 || size > 512<<20 {
		return Part{}, errors.New("file exceeds the Manus upload limit of 512 MiB")
	}
	var upload struct {
		File struct {
			ID string `json:"id"`
		} `json:"file"`
		UploadURL string `json:"upload_url"`
	}
	if err := c.post(ctx, "file.upload", map[string]string{"filename": filename}, &upload); err != nil {
		return Part{}, err
	}
	id := upload.File.ID
	target, err := url.Parse(upload.UploadURL)
	if err != nil || !secureURL(target) || id == "" {
		return Part{}, errors.New("invalid file ID or upload URL in Manus response")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// Only the file bytes go to the presigned URL. Keep the API key on the
	// Manus origin and keep the signed query out of error reports.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.UploadURL, io.LimitReader(r, size))
	if err != nil {
		return Part{}, errors.New("cannot build upload request")
	}
	req.ContentLength = size
	resp, err := c.http.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return Part{}, fmt.Errorf("upload %q: %w", filename, err)
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Part{}, fmt.Errorf("upload %q: HTTP %d", filename, resp.StatusCode)
	}
	check, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	for {
		var info struct {
			File struct {
				Status string `json:"status"`
				Error  string `json:"error_message"`
			} `json:"file"`
		}
		if err := c.get(check, "file.detail", url.Values{"file_id": {id}}, &info); err != nil {
			return Part{}, err
		}
		switch info.File.Status {
		case "uploaded":
			return Part{Type: "file", FileID: id, Filename: filename}, nil
		case "pending":
			select {
			case <-check.Done():
				return Part{}, check.Err()
			case <-time.After(time.Second):
			}
		default:
			return Part{}, fmt.Errorf("file %q upload status %q: %s", filename, info.File.Status, info.File.Error)
		}
	}
}
