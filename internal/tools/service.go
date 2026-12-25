// Package tools owns the control-device tool mechanics: the byte-stable LLM
// tool schema, argument decoding, device resolution, the capability
// allowlist and the guarded execution loop. Policy - identity gates, the
// user allowlist, deny counters and prompt assembly - stays in the chat
// module (owner decision D13).
package tools

import (
	"context"

	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"go.uber.org/zap"
)

// maxToolCallsPerTurn caps the platform calls one turn may issue, so a
// runaway completion stays inside the wall-clock budget.
const maxToolCallsPerTurn = 2

// Service runs the guarded control-device tool loop over the IoT service:
// schema, resolution and execution mechanics live here, while every policy
// gate (identity, user allowlist, deny counters) stays in the chat module.
type Service struct {
	iot     *iot.Service
	logger  *zap.Logger
	schema  []llm.Tool
	actions []actionSpec
}

// NewService builds the tool service and precomputes the byte-stable tool
// list from the v1 capability allowlist once, so every request offers the
// same tools.
func NewService(iotService *iot.Service, logger *zap.Logger) *Service {
	actions := v1ActionSpecs()

	return &Service{
		iot:     iotService,
		logger:  logger,
		schema:  buildToolSet(actions),
		actions: actions,
	}
}

// Schema returns the precomputed tool list: the same backing slice comes
// back on every call so the request prefix stays byte-stable and cacheable.
func (s *Service) Schema() []llm.Tool {
	return s.schema
}

// Execute runs the guarded tool loop: an expired run context degrades
// before any result, offered calls are truncated to maxToolCallsPerTurn
// with a debug log, and each call is decoded, guarded, resolved and posted
// through the IoT service. A platform failure with no step recorded yet
// degrades too; otherwise the deterministic post-action report is
// returned. The allowlist and snapshot-presence gates run in chat before
// Execute.
func (s *Service) Execute(
	runCtx context.Context,
	snapshot iot.Snapshot,
	calls []llm.ToolCall,
) (string, bool) {
	if runCtx.Err() != nil {
		return "", true
	}

	if len(calls) > maxToolCallsPerTurn {
		s.logger.Debug("tool calls truncated to cap",
			zap.Int("offered", len(calls)),
			zap.Int("cap", maxToolCallsPerTurn))
		calls = calls[:maxToolCallsPerTurn]
	}

	results := make([]stepResult, 0, len(calls))
	for _, call := range calls {
		step, platformFailed := s.executeToolCall(runCtx, snapshot, call)
		if platformFailed && len(results) == 0 {
			return "", true
		}

		results = append(results, step)
	}

	return buildActionReport(results), false
}

// executeToolCall runs one control_device call: reject a call whose function
// name is not the control-device tool, decode arguments, check the
// capability allowlist, resolve the device against the snapshot, then post the
// action under the adapter's per-call timeout. platformFailed reports a
// transport-level failure with no per-step result, which the caller turns into
// the state-only degrade while nothing has been executed yet.
func (s *Service) executeToolCall(
	ctx context.Context,
	snapshot iot.Snapshot,
	call llm.ToolCall,
) (stepResult, bool) {
	if call.Name != controlDeviceName {
		return unknownToolNameStep(), false
	}
	args, err := decodeToolArguments(call.Arguments)
	if err != nil {
		return stepResult{
			name:    unknownStepName,
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unparsableReason,
		}, false
	}
	spec, ok := findAction(s.actions, args.Action)
	if !ok {
		return stepResult{
			name:    stepName(args.Device),
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unknownActionReason,
		}, false
	}

	device, ok := resolveDevice(snapshot, args.Device)
	if !ok {
		return stepResult{
			name:    stepName(args.Device),
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unknownDeviceReason,
		}, false
	}

	var value any
	if spec.numeric {
		if args.Value == nil || *args.Value < brightnessMin || *args.Value > brightnessMax {
			return stepResult{
				name:    device.Name,
				phrase:  "",
				status:  iot.ActionStatusError,
				errText: invalidValueReason,
			}, false
		}

		value = *args.Value
	} else {
		value = spec.onValue
	}

	request := iot.ActionRequest{
		Devices: []iot.DeviceAction{
			{
				ID: device.ID,
				Actions: []iot.CapabilityAction{
					{
						Type: spec.capability,
						State: map[string]any{
							"instance": spec.instance,
							"value":    value,
						},
					},
				},
			},
		},
	}

	phrase := actionPhraseFor(spec, value)
	results, execErr := s.iot.ExecuteAction(ctx, request)
	if execErr != nil {
		return stepResult{
			name:    device.Name,
			phrase:  phrase,
			status:  iot.ActionStatusError,
			errText: platformErrPhrase(execErr),
		}, true
	}

	if len(results) == 0 {
		return stepResult{
			name:    device.Name,
			phrase:  phrase,
			status:  iot.ActionStatusError,
			errText: platformReason,
		}, true
	}

	step := stepResult{
		name:    device.Name,
		phrase:  phrase,
		status:  results[0].Status,
		errText: "",
	}
	if results[0].Status != iot.ActionStatusDone {
		step.errText = actionErrPhrase(results[0].ErrorCode)
	}

	return step, false
}
