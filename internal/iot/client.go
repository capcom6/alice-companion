package iot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	restkit "github.com/capcom6/go-restkit"
)

const (
	// baseURL is the fixed host of the Yandex Smart Home platform API.
	baseURL = "https://api.iot.yandex.net"
	// redactionPlaceholder replaces any accidental token occurrence in logs and errors.
	redactionPlaceholder = "[REDACTED]"
)

// Client calls the Yandex Smart Home user-app API with a personal OAuth
// token. It is deliberately pure (decision D15/C1): no logger and no
// metrics - the service layer owns both and receives the per-call response
// metadata through callMeta so it can build every log line itself.
type Client struct {
	config Config
	rest   *restkit.Client
}

// NewClient builds the platform client over the shared HTTP client.
func NewClient(config Config, httpClient *http.Client) *Client {
	restClient, err := restkit.NewClient(restkit.Config{BaseURL: baseURL, Client: httpClient})
	if err != nil {
		// Unreachable: baseURL is a compile-time constant absolute URL, so
		// restkit cannot reject it; fail fast rather than run nil-wired.
		panic(fmt.Sprintf("build iot rest client: %v", err))
	}

	return &Client{config: config, rest: restClient}
}

// snapshot fetches the user's devices and scenarios from GET /v1.0/user/info.
func (c *Client) snapshot(ctx context.Context) (Snapshot, callMeta, error) {
	var snapshot Snapshot

	meta, err := c.do(ctx, http.MethodGet, "/v1.0/user/info", nil, &snapshot)
	if err != nil {
		return Snapshot{}, meta, err
	}

	return snapshot, meta, nil
}

// executeAction posts device actions to POST /v1.0/devices/actions and returns one result per step.
func (c *Client) executeAction(ctx context.Context, request ActionRequest) ([]ActionResult, callMeta, error) {
	var response actionResponse

	meta, err := c.do(ctx, http.MethodPost, "/v1.0/devices/actions", request, &response)
	if err != nil {
		return nil, meta, err
	}

	return newActionResults(response), meta, nil
}

// runScenario starts a scenario; success is the platform status "ok" with no
// per-device results. A 2xx body reporting any other status fails closed as
// ErrRequestFailed, matching executeAction's body-handling style.
func (c *Client) runScenario(ctx context.Context, scenarioID string) (callMeta, error) {
	var response scenarioResponse

	meta, err := c.do(
		ctx,
		http.MethodPost,
		"/v1.0/scenarios/"+url.PathEscape(scenarioID)+"/actions",
		nil,
		&response,
	)
	if err != nil {
		return meta, err
	}

	if response.Status != "ok" {
		return meta, fmt.Errorf("scenario status %s: %w", redact(response.Status, c.config.Token), ErrRequestFailed)
	}

	return meta, nil
}

// do performs one platform call through go-restkit under the configured
// per-call timeout. The body is read raw so the response envelope can be
// decoded for the service layer's log line before the target value, exactly
// like the hand-rolled flow it replaced.
func (c *Client) do(ctx context.Context, method, path string, payload, out any) (callMeta, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+c.config.Token)

	var raw json.RawMessage
	if err := c.rest.Do(callCtx, method, path, headers, payload, &raw); err != nil {
		return c.callError(err)
	}

	var meta callMeta
	_ = json.Unmarshal(raw, &meta)

	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return meta, fmt.Errorf("decode iot response: %w", err)
		}
	}

	return meta, nil
}

// callError maps a restkit failure onto the module's sentinel set and pulls
// the response envelope out of an API error body. Error strings are shaped
// here (redaction included); logging belongs to the service layer.
func (c *Client) callError(err error) (callMeta, error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded):
		return callMeta{}, fmt.Errorf("iot request exceeded %s: %w", c.config.Timeout, ErrTimeout)
	case restkit.IsInternalError(err):
		// Internal errors derive only from payload, path or JSON shape -
		// never from request headers - so the chained text stays token-free
		// while the sentinel chain survives for the caller's classification.
		return callMeta{}, fmt.Errorf("decode iot response: %w: %w", err, ErrRequestFailed)
	case restkit.IsAPIError(err):
		apiErr, _ := restkit.AsAPIError(err)

		var meta callMeta
		_ = json.Unmarshal(apiErr.Body, &meta)
		meta.Status = apiErr.StatusCode

		return meta, statusError(apiErr.StatusCode)
	default:
		// Infrastructure (or unknown) failure: the raw transport error may
		// echo request material such as the Authorization header, so only
		// its redacted text is carried and the returned error stays
		// anchored on the sentinel.
		return callMeta{}, fmt.Errorf(
			"iot transport failure (%s): %w",
			redact(err.Error(), c.config.Token),
			ErrRequestFailed,
		)
	}
}

// statusError maps a non-2xx platform status onto a sentinel error.
func statusError(statusCode int) error {
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: status %d", ErrUnauthorized, statusCode)
	case http.StatusNotFound:
		return fmt.Errorf("%w: status %d", ErrNotFound, statusCode)
	default:
		return fmt.Errorf("%w: status %d", ErrRequestFailed, statusCode)
	}
}

// callMeta carries one platform call's response metadata from the client to
// the service layer: the request_id/message envelope decoded from the
// response body, plus the HTTP status when an error response arrived (zero
// otherwise). The service builds every request log line from it.
type callMeta struct {
	RequestID string `json:"request_id"`
	Message   string `json:"message"`
	Status    int    `json:"-"`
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
