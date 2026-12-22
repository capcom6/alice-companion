package iot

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
	"strings"

	"go.uber.org/zap"
)

const (
	// baseURL is the fixed host of the Yandex Smart Home platform API.
	baseURL = "https://api.iot.yandex.net"
	// maxResponseBody caps how much of a platform response is read.
	maxResponseBody = 1 << 20
	// redactionPlaceholder replaces any accidental token occurrence in logs and errors.
	redactionPlaceholder = "[REDACTED]"
)

// Client calls the Yandex Smart Home user-app API with a personal OAuth token.
type Client struct {
	config     Config
	httpClient *http.Client
	metrics    *Metrics
	logger     *zap.Logger
}

// NewClient builds the platform client over the shared HTTP client.
func NewClient(config Config, httpClient *http.Client, metrics *Metrics, logger *zap.Logger) *Client {
	if config.Token == "" {
		logger.Info("IoT disabled: no token configured")
	}

	return &Client{config: config, httpClient: httpClient, metrics: metrics, logger: logger}
}

// Snapshot fetches the user's devices and scenarios from GET /v1.0/user/info.
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	var snapshot Snapshot
	if err := c.do(ctx, http.MethodGet, "/v1.0/user/info", nil, &snapshot); err != nil {
		return Snapshot{}, err
	}

	return snapshot, nil
}

// ExecuteAction posts device actions to POST /v1.0/devices/actions and returns one result per step.
func (c *Client) ExecuteAction(ctx context.Context, request ActionRequest) ([]ActionResult, error) {
	c.metrics.IncAction()

	body, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode device actions: %w", err)
	}

	var response actionResponse
	if err = c.do(ctx, http.MethodPost, "/v1.0/devices/actions", body, &response); err != nil {
		return nil, err
	}

	return newActionResults(response), nil
}

// RunScenario starts a scenario; success is the platform status "ok" with no
// per-device results. A 2xx body reporting any other status fails closed as
// ErrRequestFailed, matching ExecuteAction's body-handling style.
func (c *Client) RunScenario(ctx context.Context, scenarioID string) error {
	c.metrics.IncAction()

	var response scenarioResponse
	if err := c.do(
		ctx,
		http.MethodPost,
		"/v1.0/scenarios/"+url.PathEscape(scenarioID)+"/actions",
		nil,
		&response,
	); err != nil {
		return err
	}

	if response.Status != "ok" {
		return fmt.Errorf("scenario status %s: %w", redact(response.Status, c.config.Token), ErrRequestFailed)
	}

	return nil
}

// do performs one platform call under the configured per-call timeout.
func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	callCtx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	request, err := http.NewRequestWithContext(callCtx, method, baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build iot request: %w", err)
	}

	request.Header.Set("Authorization", "Bearer "+c.config.Token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return c.transportError(err)
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBody))
	if err != nil {
		return fmt.Errorf("read iot response: %w", err)
	}

	var meta responseMeta
	_ = json.Unmarshal(payload, &meta)

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return c.statusError(response.StatusCode, meta)
	}

	if out != nil {
		if err = json.Unmarshal(payload, out); err != nil {
			c.logger.Info("IoT response decode failed",
				zap.String("request_id", meta.RequestID),
				zap.String("error", redact(err.Error(), c.config.Token)))

			return fmt.Errorf("decode iot response: %w", err)
		}
	}

	c.logger.Debug("IoT request succeeded", zap.String("request_id", meta.RequestID))

	return nil
}

// transportError classifies a transport failure without leaking the token.
func (c *Client) transportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		c.logger.Info("IoT request timed out", zap.Duration("timeout", c.config.Timeout))

		return fmt.Errorf("iot request exceeded %s: %w", c.config.Timeout, ErrTimeout)
	}

	c.logger.Info("IoT transport failure", zap.String("error", redact(err.Error(), c.config.Token)))

	// The raw transport error may echo request material such as the
	// Authorization header, so only its redacted text is carried and the
	// returned error stays anchored on the sentinel.
	return fmt.Errorf("iot transport failure (%s): %w", redact(err.Error(), c.config.Token), ErrRequestFailed)
}

// statusError maps a non-2xx platform status onto a sentinel error.
func (c *Client) statusError(statusCode int, meta responseMeta) error {
	c.logger.Info("IoT request failed",
		zap.Int("status", statusCode),
		zap.String("request_id", meta.RequestID),
		zap.String("message", redact(meta.Message, c.config.Token)))

	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: status %d", ErrUnauthorized, statusCode)
	case http.StatusNotFound:
		return fmt.Errorf("%w: status %d", ErrNotFound, statusCode)
	default:
		return fmt.Errorf("%w: status %d", ErrRequestFailed, statusCode)
	}
}

// scenarioResponse is the wire body of POST /v1.0/scenarios/{id}/actions.
type scenarioResponse struct {
	Status string `json:"status"`
}

// redact replaces every occurrence of the token with a placeholder.
func redact(text, secret string) string {
	if secret == "" {
		return text
	}

	return strings.ReplaceAll(text, secret, redactionPlaceholder)
}
