package tools

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/capcom6/alice-companion/internal/iot"
)

const (
	onOffCapability    = "devices.capabilities.on_off"
	rangeCapability    = "devices.capabilities.range"
	brightnessInstance = "brightness"
	onInstance         = "on"

	brightnessMin = 0
	brightnessMax = 100
)

// actionSpec binds one spoken tool action to its Yandex capability payload.
// The v1 list is the capability allowlist: only entries here can reach the
// platform, and it stays conservative and owner-tweakable.
type actionSpec struct {
	name       string
	capability string
	instance   string
	onValue    bool
	numeric    bool
}

// v1ActionSpecs is the conservative v1 registry: reversible on/off and
// brightness only. Temperature-class setters are deliberately absent until
// the adapter DTO proves them out.
func v1ActionSpecs() []actionSpec {
	return []actionSpec{
		{
			name:       "turn_on",
			capability: onOffCapability,
			instance:   onInstance,
			onValue:    true,
			numeric:    false,
		},
		{
			name:       "turn_off",
			capability: onOffCapability,
			instance:   onInstance,
			onValue:    false,
			numeric:    false,
		},
		{
			name:       "set_brightness",
			capability: rangeCapability,
			instance:   brightnessInstance,
			onValue:    false,
			numeric:    true,
		},
	}
}

// deviceActionArgs is the decoded control_device argument payload.
type deviceActionArgs struct {
	Device string   `json:"device"`
	Action string   `json:"action"`
	Value  *float64 `json:"value"`
}

// findAction looks the requested action up in the capability allowlist.
func findAction(actions []actionSpec, name string) (actionSpec, bool) {
	for _, action := range actions {
		if action.name == name {
			return action, true
		}
	}

	return actionSpec{}, false
}

// resolveDevice maps a model-supplied device reference (id, name or alias,
// case-insensitive) onto the snapshot device.
func resolveDevice(snapshot iot.Snapshot, reference string) (iot.Device, bool) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return iot.Device{}, false
	}

	for _, device := range snapshot.Devices {
		if device.ID == reference {
			return device, true
		}
	}

	lowered := strings.ToLower(reference)
	for _, device := range snapshot.Devices {
		if strings.ToLower(device.Name) == lowered {
			return device, true
		}
		for _, alias := range device.Aliases {
			if strings.ToLower(alias) == lowered {
				return device, true
			}
		}
	}

	return iot.Device{}, false
}

// decodeToolArguments parses the model's JSON argument payload.
func decodeToolArguments(raw string) (deviceActionArgs, error) {
	var args deviceActionArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return deviceActionArgs{}, fmt.Errorf("decode tool arguments: %w", err)
	}

	return args, nil
}

// stepName picks the spoken name for a step that failed before a device was
// resolved: the model's own reference, or a generic label.
func stepName(reference string) string {
	if name := strings.TrimSpace(reference); name != "" {
		return name
	}

	return unknownStepName
}
