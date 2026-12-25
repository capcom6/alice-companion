package iot

// ActionStatus is the per-step outcome of one executed device action.
type ActionStatus string

// Action statuses reported in action_result.status.
const (
	// ActionStatusDone reports that the device state changed successfully.
	ActionStatusDone ActionStatus = "DONE"
	// ActionStatusError reports that the device rejected the action.
	ActionStatusError ActionStatus = "ERROR"
)

// Platform error codes reported in action_result.error_code.
const (
	// CodeDeviceUnreachable reports an offline or unreachable device.
	CodeDeviceUnreachable = "DEVICE_UNREACHABLE"
	// CodeInvalidAction reports an action the device cannot execute.
	CodeInvalidAction = "INVALID_ACTION"
	// CodeInvalidValue reports a value outside the allowed range.
	CodeInvalidValue = "INVALID_VALUE"
	// CodeNotSupportedInCurrentMode reports an action forbidden by the current device mode.
	CodeNotSupportedInCurrentMode = "NOT_SUPPORTED_IN_CURRENT_MODE"
	// CodeInternalError reports a platform-side internal failure.
	CodeInternalError = "INTERNAL_ERROR"
)

// envelope is the status/request_id header carried by every platform
// response body.
type envelope struct {
	Status    string `json:"status"`
	RequestID string `json:"request_id"`
}

// meta extracts the success-path call metadata from the envelope. The
// promoted method satisfies metaCarrier for every response type embedding
// envelope, so no per-type methods are needed.
func (e *envelope) meta() callMeta {
	return callMeta{RequestID: e.RequestID, Message: "", Status: 0}
}

// Snapshot is the device and scenario state returned by GET /v1.0/user/info.
type Snapshot struct {
	envelope

	Devices   []Device   `json:"devices"`
	Scenarios []Scenario `json:"scenarios"`
}

// Device is one user device as reported by the platform snapshot.
type Device struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Aliases      []string     `json:"aliases"`
	Type         string       `json:"type"`
	Room         string       `json:"room"`
	HouseholdID  string       `json:"household_id"`
	Capabilities []Capability `json:"capabilities"`
	Properties   []Property   `json:"properties"`
}

// Capability is one device capability with its parameters and current state.
type Capability struct {
	Type        string         `json:"type"`
	Retrievable bool           `json:"retrievable"`
	Parameters  map[string]any `json:"parameters"`
	State       map[string]any `json:"state"`
}

// Property is one device sensor property with its parameters and current state.
type Property struct {
	Type        string         `json:"type"`
	Retrievable bool           `json:"retrievable"`
	Parameters  map[string]any `json:"parameters"`
	State       map[string]any `json:"state"`
}

// Scenario is one user scenario; inactive scenarios cannot be started.
type Scenario struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsActive bool   `json:"is_active"`
}

// ActionRequest is the request body of POST /v1.0/devices/actions.
type ActionRequest struct {
	Devices []DeviceAction `json:"devices"`
}

// DeviceAction groups the capability actions targeted at one device.
type DeviceAction struct {
	ID      string             `json:"id"`
	Actions []CapabilityAction `json:"actions"`
}

// CapabilityAction is one capability command with its target state.
type CapabilityAction struct {
	Type  string         `json:"type"`
	State map[string]any `json:"state"`
}

// ActionResult is the flattened per-step outcome of one executed capability action.
type ActionResult struct {
	DeviceID     string       `json:"device_id"`
	Type         string       `json:"type"`
	Instance     string       `json:"instance"`
	Status       ActionStatus `json:"status"`
	ErrorCode    string       `json:"error_code,omitempty"`
	ErrorMessage string       `json:"error_message,omitempty"`
}

// actionResponse is the wire body of POST /v1.0/devices/actions.
type actionResponse struct {
	envelope

	Devices []actionDeviceResponse `json:"devices"`
}

// actionDeviceResponse is one device entry of the action response.
type actionDeviceResponse struct {
	ID           string                     `json:"id"`
	Capabilities []actionCapabilityResponse `json:"capabilities"`
}

// actionCapabilityResponse is one capability entry of the action response.
type actionCapabilityResponse struct {
	Type  string              `json:"type"`
	State actionStateResponse `json:"state"`
}

// actionStateResponse is the capability state entry carrying the action result.
type actionStateResponse struct {
	Instance     string           `json:"instance"`
	ActionResult actionResultWire `json:"action_result"`
}

// actionResultWire is the wire form of a per-step action result.
type actionResultWire struct {
	Status       string `json:"status"`
	ErrorCode    string `json:"error_code"`
	ErrorMessage string `json:"error_message"`
}

// newActionResults flattens the nested action response into per-step results.
func newActionResults(response actionResponse) []ActionResult {
	results := make([]ActionResult, 0, len(response.Devices))
	for _, device := range response.Devices {
		for _, capability := range device.Capabilities {
			results = append(results, ActionResult{
				DeviceID:     device.ID,
				Type:         capability.Type,
				Instance:     capability.State.Instance,
				Status:       ActionStatus(capability.State.ActionResult.Status),
				ErrorCode:    capability.State.ActionResult.ErrorCode,
				ErrorMessage: capability.State.ActionResult.ErrorMessage,
			})
		}
	}

	return results
}
