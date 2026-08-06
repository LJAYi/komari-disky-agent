package extensions

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ClientConfig struct {
	URL        string
	Token      string
	Timeout    time.Duration
	MaxRetries int
	HTTPClient *http.Client
	RetryDelay func(int) time.Duration
}

// Client posts extension snapshots using the existing Komari Agent token.
type Client struct {
	url        string
	token      string
	maxRetries int
	http       *http.Client
	retryDelay func(int) time.Duration
}

func NewClient(config ClientConfig) (*Client, error) {
	parsed, err := url.Parse(config.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid snapshot URL %q", config.URL)
	}
	if config.Token == "" {
		return nil, fmt.Errorf("agent token is required")
	}
	if config.MaxRetries < 0 {
		return nil, fmt.Errorf("max retries cannot be negative")
	}
	if config.Timeout <= 0 {
		config.Timeout = 10 * time.Second
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: config.Timeout}
	} else if config.Timeout > 0 {
		copy := *client
		copy.Timeout = config.Timeout
		client = &copy
	}
	delay := config.RetryDelay
	if delay == nil {
		delay = func(attempt int) time.Duration { return time.Duration(attempt) * time.Second }
	}
	return &Client{
		url: config.URL, token: config.Token, maxRetries: config.MaxRetries,
		http: client, retryDelay: delay,
	}, nil
}

func NewSnapshotID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(raw[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32], nil
}

// Post retries the same serialized snapshot, preserving snapshot_id and sequence.
func (c *Client) Post(ctx context.Context, snapshot Snapshot) error {
	if snapshot.Resources == nil {
		snapshot.Resources = []Resource{}
	}
	if snapshot.Relationships == nil {
		snapshot.Relationships = []Relationship{}
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}
	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(c.retryDelay(attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if err := c.postOnce(ctx, payload, snapshot); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func (c *Client) postOnce(ctx context.Context, body []byte, snapshot Snapshot) error {
	endpoint, err := url.Parse(c.url)
	if err != nil {
		return err
	}
	query := endpoint.Query()
	query.Set("token", c.token)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "komari-disky-agent")
	req.Header.Set("Idempotency-Key", snapshot.SnapshotID)
	req.Header.Set("X-Komari-Snapshot-Sequence", strconv.FormatUint(snapshot.Sequence, 10))
	response, err := c.http.Do(req)
	if err != nil {
		return redactRequestError(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("snapshot endpoint returned %s: %s", response.Status, strings.TrimSpace(string(message)))
	}
	return nil
}

func redactRequestError(err error) error {
	var requestError *url.Error
	if !errors.As(err, &requestError) {
		return err
	}
	redacted := *requestError
	if parsed, parseErr := url.Parse(redacted.URL); parseErr == nil {
		query := parsed.Query()
		if query.Has("token") {
			query.Set("token", "REDACTED")
			parsed.RawQuery = query.Encode()
		}
		redacted.URL = parsed.String()
	}
	return &redacted
}
