// Package manus implements the parts of Manus Open API v2 used by the ACP adapter.
package manus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.manus.ai/v2"

type Client struct {
	base, key string
	http      *http.Client
}

func New(base, key string) (*Client, error) {
	base = strings.TrimRight(base, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || !secureURL(u) || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("expected an HTTPS or loopback HTTP Manus API base URL without credentials, query or fragment")
	}
	if u.Path == "" {
		base += "/v2"
	}
	return &Client{
		base: base,
		key:  strings.TrimSpace(key),
		http: &http.Client{
			// Never redirect an API key or a file upload to another origin.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func secureURL(u *url.URL) bool {
	if u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))
}

func (c *Client) BaseURL() string     { return c.base }
func (c *Client) Authenticated() bool { return c.key != "" }

type envelope struct {
	OK        bool   `json:"ok"`
	RequestID string `json:"request_id"`
	Error     struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Manus sends Unix times both as JSON integers and as quoted decimal
// integers. Preserve the API's units and emit an integer to ACP and CLI clients.
type timestamp int64

func (t *timestamp) UnmarshalJSON(data []byte) error {
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return fmt.Errorf("decode Manus timestamp: %w", err)
	}
	if number == "" { // null
		*t = 0
		return nil
	}
	value, err := number.Int64()
	if err != nil {
		return fmt.Errorf("decode Manus timestamp: %w", err)
	}
	*t = timestamp(value)
	return nil
}

func (c *Client) post(ctx context.Context, method string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	// A write might already have been accepted. Repeating it could start a
	// second billable task, even if we never received its response.
	_, _, err = c.request(ctx, method, nil, data, out)
	return err
}

func (c *Client) get(ctx context.Context, method string, query url.Values, out any) error {
	for attempt := 0; ; attempt++ {
		status, after, err := c.request(ctx, method, query, nil, out)
		if err == nil || ctx.Err() != nil || attempt >= 3 || (status != http.StatusTooManyRequests && status < 500) {
			return err
		}
		delay := time.Second << attempt
		if after > delay {
			delay = after
		}
		if delay > time.Minute {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (c *Client) request(ctx context.Context, method string, query url.Values, payload []byte, out any) (int, time.Duration, error) {
	if !c.Authenticated() {
		return 0, 0, errors.New("set MANUS_API_KEY to use the Manus API")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	verb, endpoint := http.MethodGet, c.base+"/"+method
	if payload != nil {
		verb = http.MethodPost
	}
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, verb, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("x-manus-api-key", c.key)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, 0, fmt.Errorf("request to Manus %s: %w", method, err)
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	retry := retryDelay(resp.Header.Get("Retry-After"))
	const limit = 32 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return status, retry, fmt.Errorf("request to Manus %s: %w", method, err)
	}
	if len(b) > limit {
		return status, retry, fmt.Errorf("response from Manus %s exceeds %d bytes", method, limit)
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return status, retry, fmt.Errorf("invalid response from Manus %s (HTTP %d): %w", method, status, err)
	}
	if status < 200 || status >= 300 || !env.OK {
		msg := fmt.Sprintf("Manus %s (HTTP %d, request %s): %s %s", method, status, env.RequestID, env.Error.Code, env.Error.Message)
		return status, retry, errors.New(strings.ReplaceAll(msg, c.key, "[redacted]"))
	}
	if out != nil {
		if err = json.Unmarshal(b, out); err != nil {
			err = fmt.Errorf("decode Manus %s response (request %s): %w", method, env.RequestID, err)
		}
	}
	return status, retry, err
}

func retryDelay(s string) time.Duration {
	if secs, err := strconv.Atoi(s); err == nil {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(s); err == nil {
		return time.Until(t)
	}
	return 0
}
