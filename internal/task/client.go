package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	PriorityDefault = "default"
	PriorityLow     = "low"
	PriorityHigh    = "high"
)

type client struct {
	root string
	base *url.URL
	key  string
}

func newClient(secret string) (*client, error) {
	root := os.Getenv("UPSCALER_MEDIA_ROOT")
	if root == "" {
		return nil, errors.New("UPSCALER_MEDIA_ROOT is required")
	}
	key := os.Getenv(secret)
	if key == "" {
		return nil, fmt.Errorf("%s is required", secret)
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	endpoint := os.Getenv("UPSCALER_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080"
	}
	base, err := url.Parse(endpoint)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("UPSCALER_URL must be an HTTP or HTTPS base URL without credentials")
	}
	return &client{root, base, key}, nil
}

func (c *client) relative(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(c.root, absolute)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("path must be inside UPSCALER_MEDIA_ROOT")
	}
	return filepath.ToSlash(rel), nil
}

func Add(ctx context.Context, path, priority string, force bool) error {
	c, err := newClient("UPSCALER_API_KEY")
	if err != nil {
		return err
	}
	rel, err := c.relative(path)
	if err != nil {
		return err
	}
	return c.enqueue(ctx, rel, priority, force)
}

func (c *client) enqueue(ctx context.Context, path, priority string, force bool) error {
	return c.post(ctx, "/api/v1/jobs", struct {
		Path     string `json:"path"`
		Priority string `json:"priority"`
		Force    bool   `json:"force,omitempty"`
	}{path, priority, force}, 202, false)
}

func RemoveUpscaled(ctx context.Context, path string) error {
	if !utf8.ValidString(path) {
		return errors.New("removal path must be valid UTF-8")
	}
	for _, component := range strings.Split(filepath.ToSlash(path), "/") {
		if component == ".." {
			return errors.New("removal path must not contain '..' components")
		}
	}
	c, err := newClient("UPSCALER_DASHBOARD_PASSWORD")
	if err != nil {
		return err
	}
	rel, err := c.relative(path)
	if err != nil {
		return err
	}
	if !utf8.ValidString(rel) {
		return errors.New("root-relative removal path must be valid UTF-8")
	}
	return c.post(ctx, "/dashboard/api/files/remove-upscaled", map[string]string{"path": rel}, 204, true)
}

var httpClient = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *client) post(ctx context.Context, route string, data any, status int, basic bool) error {
	body, err := json.Marshal(data)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base.JoinPath(route).String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if basic {
		req.SetBasicAuth("admin", c.key)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("upscaler: %s: %s", res.Status, strings.TrimSpace(string(detail)))
	}
	_, err = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	return err
}
