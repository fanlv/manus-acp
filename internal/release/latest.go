// Package release checks and installs stable manus-acp releases from GitHub.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	releases  = "https://github.com/fanlv/manus-acp/releases"
	latestAPI = "https://api.github.com/repos/fanlv/manus-acp/releases/latest"
)

// Latest returns X.Y.Z. The first redirect contains the tag, so a check needs
// neither a release asset download nor a request against the API rate limit.
func Latest(ctx context.Context) (string, error) {
	client := &http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	version, err := redirectVersion(ctx, client)
	if err == nil || ctx.Err() != nil {
		return version, err
	}
	version, fallbackErr := apiVersion(ctx, client)
	if fallbackErr != nil {
		return "", fmt.Errorf("check latest release: %w", errors.Join(err, fallbackErr))
	}
	return version, nil
}

func redirectVersion(ctx context.Context, client *http.Client) (string, error) {
	resp, err := request(ctx, client, http.MethodHead, releases+"/latest")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	location, err := resp.Location()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || err != nil {
		return "", fmt.Errorf("github.com: expected a release redirect, got HTTP %d", resp.StatusCode)
	}
	tag, ok := strings.CutPrefix(location.String(), releases+"/tag/")
	if !ok || !stableTag(tag) {
		return "", errors.New("github.com: invalid stable release redirect")
	}
	return tag[1:], nil
}

func apiVersion(ctx context.Context, client *http.Client) (string, error) {
	resp, err := request(ctx, client, http.MethodGet, latestAPI)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("api.github.com: HTTP %s", resp.Status)
	}
	var metadata struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&metadata); err != nil {
		return "", fmt.Errorf("decode GitHub release: %w", err)
	}
	if metadata.Draft || metadata.Prerelease || !stableTag(metadata.Tag) {
		return "", errors.New("api.github.com: invalid stable release")
	}
	return metadata.Tag[1:], nil
}

func stableTag(tag string) bool {
	return tag != "" && semver.Canonical(tag) == tag && semver.Prerelease(tag) == ""
}

func request(ctx context.Context, client *http.Client, method, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		// The final URL may contain a signed asset token. Keep the host and cause.
		host := req.URL.Host
		var failure *url.Error
		if errors.As(err, &failure) {
			if u, parseErr := url.Parse(failure.URL); parseErr == nil && u.Host != "" {
				host = u.Host
			}
			err = failure.Err
		}
		return nil, fmt.Errorf("%s %s: %w", method, host, err)
	}
	return resp, nil
}
