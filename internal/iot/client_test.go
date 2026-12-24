package iot_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const testToken = "y0-test-token-must-stay-secret"

const snapshotPayload = `{
	"status": "ok",
	"request_id": "req-snapshot-1",
	"rooms": [{"id": "room-1", "name": "Гостиная", "household_id": "household-1", "devices": ["lamp-1"]}],
	"devices": [
		{
			"id": "lamp-1",
			"name": "Лампочка",
			"aliases": ["Свет"],
			"type": "devices.types.light",
			"external_id": "ext-1",
			"skill_id": "skill-1",
			"household_id": "household-1",
			"room": "room-1",
			"groups": ["group-1"],
			"capabilities": [
				{
					"reportable": false,
					"retrievable": true,
					"type": "devices.capabilities.on_off",
					"parameters": {"split": false},
					"state": {"instance": "on", "value": true},
					"last_updated": 1626681729.2964342
				}
			],
			"properties": []
		},
		{
			"id": "vac-1",
			"name": "Пылесос",
			"type": "devices.types.vacuum_cleaner",
			"household_id": "household-1",
			"room": null,
			"groups": [],
			"capabilities": [],
			"properties": [
				{
					"type": "devices.properties.float",
					"retrievable": true,
					"parameters": {"instance": "battery_level", "unit": "unit.percent"},
					"state": {"instance": "battery_level", "value": 100}
				}
			]
		}
	],
	"scenarios": [
		{"id": "sc-1", "name": "Световой будильник", "is_active": true},
		{"id": "sc-2", "name": "Время уборки", "is_active": false}
	],
	"households": [{"id": "household-1", "name": "Мой дом"}]
}`

const doneActionPayload = `{
	"status": "ok",
	"request_id": "req-action-1",
	"devices": [
		{
			"id": "lamp-1",
			"capabilities": [
				{"type": "devices.capabilities.on_off", "state": {"instance": "on", "action_result": {"status": "DONE"}}},
				{"type": "devices.capabilities.range", "state": {"instance": "brightness", "action_result": {"status": "DONE"}}}
			]
		},
		{
			"id": "vac-1",
			"capabilities": [
				{"type": "devices.capabilities.on_off", "state": {"instance": "on", "action_result": {"status": "DONE"}}}
			]
		}
	]
}`

// capturedRequest is one request observed by the test server.
type capturedRequest struct {
	method      string
	path        string
	auth        string
	contentType string
	body        string
}

// rewriteTransport routes platform hosts to the local test server.
type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

// RoundTrip rewrites the request target onto the test server.
func (r *rewriteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	rewritten := request.Clone(request.Context())
	rewritten.URL.Scheme = r.target.Scheme
	rewritten.URL.Host = r.target.Host

	return r.base.RoundTrip(rewritten)
}

// newClient builds the module entry point under test. The platform client
// itself no longer carries metrics or the logger (decision D15/C1), so the
// contract tests observe it through the Service, which owns both and forwards
// the same wire calls; every assertion below stays at the client contract.
func newClient(
	t *testing.T,
	srv *httptest.Server,
	config iot.Config,
	metrics *iot.Metrics,
	logger *zap.Logger,
) *iot.Service {
	t.Helper()

	target, err := url.Parse(srv.URL)
	require.NoError(t, err)

	httpClient := &http.Client{Transport: &rewriteTransport{target: target, base: http.DefaultTransport}}

	return iot.NewService(config, httpClient, metrics, logger)
}

func captureHandler(t *testing.T, payload string) (*httptest.Server, <-chan capturedRequest) {
	t.Helper()

	captured := make(chan capturedRequest, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured <- capturedRequest{
			method:      r.Method,
			path:        r.URL.EscapedPath(),
			auth:        r.Header.Get("Authorization"),
			contentType: r.Header.Get("Content-Type"),
			body:        string(body),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)

	return srv, captured
}

func TestSnapshotQueriesUserInfo(t *testing.T) {
	t.Parallel()

	srv, captured := captureHandler(t, snapshotPayload)
	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	snapshot, err := client.Snapshot(context.Background())
	require.NoError(t, err)

	request := <-captured
	assert.Equal(t, http.MethodGet, request.method)
	assert.Equal(t, "/v1.0/user/info", request.path)
	assert.Equal(t, "Bearer "+testToken, request.auth)
	assert.Empty(t, request.contentType)
	assert.Empty(t, request.body)

	assert.Equal(t, "ok", snapshot.Status)
	assert.Equal(t, "req-snapshot-1", snapshot.RequestID)
	require.Len(t, snapshot.Devices, 2)

	lamp := snapshot.Devices[0]
	assert.Equal(t, "lamp-1", lamp.ID)
	assert.Equal(t, "Лампочка", lamp.Name)
	assert.Equal(t, []string{"Свет"}, lamp.Aliases)
	assert.Equal(t, "devices.types.light", lamp.Type)
	assert.Equal(t, "room-1", lamp.Room)
	assert.Equal(t, "household-1", lamp.HouseholdID)
	require.Len(t, lamp.Capabilities, 1)

	onOff := lamp.Capabilities[0]
	assert.Equal(t, "devices.capabilities.on_off", onOff.Type)
	assert.True(t, onOff.Retrievable)
	assert.Equal(t, map[string]any{"split": false}, onOff.Parameters)
	assert.Equal(t, map[string]any{"instance": "on", "value": true}, onOff.State)
	require.Empty(t, lamp.Properties)

	vacuum := snapshot.Devices[1]
	assert.Equal(t, "vac-1", vacuum.ID)
	assert.Equal(t, "Пылесос", vacuum.Name)
	assert.Empty(t, vacuum.Aliases)
	assert.Equal(t, "devices.types.vacuum_cleaner", vacuum.Type)
	assert.Empty(t, vacuum.Room, "JSON null room must decode to the empty string")
	assert.Equal(t, "household-1", vacuum.HouseholdID)
	require.Len(t, vacuum.Properties, 1)

	battery := vacuum.Properties[0]
	assert.Equal(t, "devices.properties.float", battery.Type)
	assert.True(t, battery.Retrievable)
	assert.Equal(t, map[string]any{"instance": "battery_level", "unit": "unit.percent"}, battery.Parameters)
	assert.Equal(t, map[string]any{"instance": "battery_level", "value": float64(100)}, battery.State)

	require.Len(t, snapshot.Scenarios, 2)
	assert.Equal(t, "sc-1", snapshot.Scenarios[0].ID)
	assert.Equal(t, "Световой будильник", snapshot.Scenarios[0].Name)
	assert.True(t, snapshot.Scenarios[0].IsActive)
	assert.Equal(t, "sc-2", snapshot.Scenarios[1].ID)
	assert.False(t, snapshot.Scenarios[1].IsActive)

	assert.InDelta(t, 0.0, testutil.ToFloat64(metrics.Actions), 0.001, "snapshot is not an action")
}

func TestExecuteActionSendsWireContractAndReturnsDone(t *testing.T) {
	t.Parallel()

	srv, captured := captureHandler(t, doneActionPayload)
	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	results, err := client.ExecuteAction(context.Background(), iot.ActionRequest{
		Devices: []iot.DeviceAction{
			{
				ID: "lamp-1",
				Actions: []iot.CapabilityAction{
					{Type: "devices.capabilities.on_off", State: map[string]any{"instance": "on", "value": true}},
				},
			},
		},
	})
	require.NoError(t, err)

	request := <-captured
	assert.Equal(t, http.MethodPost, request.method)
	assert.Equal(t, "/v1.0/devices/actions", request.path)
	assert.Equal(t, "Bearer "+testToken, request.auth)
	assert.Equal(t, "application/json", request.contentType)
	assert.JSONEq(
		t,
		`{"devices":[{"id":"lamp-1","actions":[{"type":"devices.capabilities.on_off","state":{"instance":"on","value":true}}]}]}`,
		request.body,
	)

	require.Len(t, results, 3)
	assert.Equal(t, "lamp-1", results[0].DeviceID)
	assert.Equal(t, "devices.capabilities.on_off", results[0].Type)
	assert.Equal(t, "on", results[0].Instance)
	assert.Equal(t, iot.ActionStatusDone, results[0].Status)
	assert.Empty(t, results[0].ErrorCode)
	assert.Empty(t, results[0].ErrorMessage)
	assert.Equal(t, "lamp-1", results[1].DeviceID)
	assert.Equal(t, "devices.capabilities.range", results[1].Type)
	assert.Equal(t, "brightness", results[1].Instance)
	assert.Equal(t, iot.ActionStatusDone, results[1].Status)
	assert.Equal(t, "vac-1", results[2].DeviceID)
	assert.Equal(t, iot.ActionStatusDone, results[2].Status)

	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Actions), 0.001)
}

func TestExecuteActionSurfacesPlatformErrorCodes(t *testing.T) {
	t.Parallel()

	codes := []string{
		iot.CodeDeviceUnreachable,
		iot.CodeInvalidAction,
		iot.CodeInvalidValue,
		iot.CodeNotSupportedInCurrentMode,
		iot.CodeInternalError,
	}

	for _, code := range codes {
		t.Run(code, func(t *testing.T) {
			t.Parallel()

			payload := `{"status":"ok","request_id":"req-action-err","devices":[{"id":"dev-1",` +
				`"capabilities":[{"type":"devices.capabilities.on_off","state":{"instance":"on",` +
				`"action_result":{"status":"ERROR","error_code":"` + code + `","error_message":"failed: ` + code + `"}}}]}]}`
			srv, _ := captureHandler(t, payload)
			metrics := iot.NewMetrics(prometheus.NewRegistry())
			client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

			results, err := client.ExecuteAction(context.Background(), iot.ActionRequest{
				Devices: []iot.DeviceAction{
					{
						ID: "dev-1",
						Actions: []iot.CapabilityAction{
							{
								Type:  "devices.capabilities.on_off",
								State: map[string]any{"instance": "on", "value": false},
							},
						},
					},
				},
			})
			require.NoError(t, err)
			require.Len(t, results, 1)
			assert.Equal(t, iot.ActionStatusError, results[0].Status)
			assert.Equal(t, code, results[0].ErrorCode)
			assert.Equal(t, "failed: "+code, results[0].ErrorMessage)
		})
	}
}

func TestRunScenarioReturnsSuccessOnly(t *testing.T) {
	t.Parallel()

	srv, captured := captureHandler(t, `{"request_id": "req-sc-1", "status": "ok"}`)
	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	require.NoError(t, client.RunScenario(context.Background(), "sc-1"))

	request := <-captured
	assert.Equal(t, http.MethodPost, request.method)
	assert.Equal(t, "/v1.0/scenarios/sc-1/actions", request.path)
	assert.Equal(t, "Bearer "+testToken, request.auth)
	assert.Empty(t, request.body)

	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Actions), 0.001)
}

func TestRunScenarioEscapesScenarioID(t *testing.T) {
	t.Parallel()

	srv, captured := captureHandler(t, `{"request_id": "req-sc-2", "status": "ok"}`)
	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	require.NoError(t, client.RunScenario(context.Background(), "sc/../admin"))

	request := <-captured
	assert.Equal(t, "/v1.0/scenarios/sc%2F..%2Fadmin/actions", request.path)
}

func TestErrorClassification(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		status  int
		wantErr error
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, wantErr: iot.ErrUnauthorized},
		{name: "forbidden", status: http.StatusForbidden, wantErr: iot.ErrUnauthorized},
		{name: "not found", status: http.StatusNotFound, wantErr: iot.ErrNotFound},
		{name: "bad request", status: http.StatusBadRequest, wantErr: iot.ErrRequestFailed},
		{name: "server error", status: http.StatusInternalServerError, wantErr: iot.ErrRequestFailed},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(`{"request_id":"req-cls","status":"error","message":"boom"}`))
			}))
			t.Cleanup(srv.Close)

			metrics := iot.NewMetrics(prometheus.NewRegistry())
			client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

			_, err := client.ExecuteAction(context.Background(), iot.ActionRequest{
				Devices: []iot.DeviceAction{
					{
						ID: "dev-1",
						Actions: []iot.CapabilityAction{
							{
								Type:  "devices.capabilities.on_off",
								State: map[string]any{"instance": "on", "value": true},
							},
						},
					},
				},
			})
			require.ErrorIs(t, err, test.wantErr)
			assert.Contains(t, err.Error(), "status")
		})
	}
}

func TestTimeout(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(doneActionPayload))
	}))
	t.Cleanup(srv.Close)

	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: 20 * time.Millisecond}, metrics, zap.NewNop())

	started := time.Now()
	_, err := client.ExecuteAction(context.Background(), iot.ActionRequest{
		Devices: []iot.DeviceAction{
			{
				ID: "lamp-1",
				Actions: []iot.CapabilityAction{
					{Type: "devices.capabilities.on_off", State: map[string]any{"instance": "on", "value": true}},
				},
			},
		},
	})
	elapsed := time.Since(started)

	require.ErrorIs(t, err, iot.ErrTimeout)
	assert.Less(t, elapsed, time.Second)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Actions), 0.001)
}

func TestTokenNeverAppearsInLogsOrErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"request_id":"req-redact-1","status":"error","message":"upstream failure ` +
			testToken + `"}`))
	}))
	t.Cleanup(srv.Close)

	core, logs := observer.New(zapcore.DebugLevel)
	metrics := iot.NewMetrics(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.New(core))

	_, err := client.ExecuteAction(context.Background(), iot.ActionRequest{
		Devices: []iot.DeviceAction{
			{
				ID: "dev-1",
				Actions: []iot.CapabilityAction{
					{Type: "devices.capabilities.on_off", State: map[string]any{"instance": "on", "value": true}},
				},
			},
		},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), testToken)
	assert.Contains(t, err.Error(), "500")

	entries := logs.All()
	require.NotEmpty(t, entries, "failure must be logged for incidents")

	requestIDLogged := false
	for _, entry := range entries {
		assert.NotContains(t, entry.Message, testToken)
		for _, field := range entry.Context {
			assert.NotContains(t, field.String, testToken)
			if field.Key == "request_id" && field.String == "req-redact-1" {
				requestIDLogged = true
			}
		}
	}
	assert.True(t, requestIDLogged, "request_id must be logged for incidents")
}

func TestActionsCounterIncrements(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	metrics := iot.NewMetrics(reg)
	srv, _ := captureHandler(t, `{"status":"ok","request_id":"req-m-1","devices":[]}`)
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	_, err := client.ExecuteAction(context.Background(), iot.ActionRequest{Devices: []iot.DeviceAction{}})
	require.NoError(t, err)
	require.NoError(t, client.RunScenario(context.Background(), "sc-1"))

	assert.InDelta(t, 2.0, testutil.ToFloat64(metrics.Actions), 0.001)

	families, err := reg.Gather()
	require.NoError(t, err)

	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}
	assert.Contains(t, names, "alice_iot_actions_total")
}
