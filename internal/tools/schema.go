package tools

import "github.com/capcom6/alice-companion/internal/llm"

const (
	// controlDeviceName is the single state-changing tool offered on every
	// authorized turn; the tool list stays byte-stable so the request prefix
	// remains cacheable.
	controlDeviceName = "control_device"
	// controlDeviceDescription tells the model when the tool may be used.
	controlDeviceDescription = "Включает, выключает или меняет яркость одного устройства умного дома. " +
		"Вызывай только когда пользователь прямо просит изменить состояние устройства."
	deviceParamDescription = "Устройство: id, название или алиас из списка состояния дома"
	actionParamDescription = "Действие: turn_on, turn_off или set_brightness"
	valueParamDescription  = "Яркость от 0 до 100, только для set_brightness"

	jsonSchemaType        = "type"
	jsonSchemaDescription = "description"
)

// buildToolSet renders the byte-stable tool list from the action allowlist.
// The enum order follows the registry order, so the request prefix never
// changes between turns.
func buildToolSet(actions []actionSpec) []llm.Tool {
	names := make([]string, 0, len(actions))
	for _, action := range actions {
		names = append(names, action.name)
	}

	return []llm.Tool{
		{
			Name:        controlDeviceName,
			Description: controlDeviceDescription,
			Parameters: map[string]any{
				jsonSchemaType: "object",
				"properties": map[string]any{
					"device": map[string]any{
						jsonSchemaType:        "string",
						jsonSchemaDescription: deviceParamDescription,
					},
					"action": map[string]any{
						jsonSchemaType:        "string",
						"enum":                names,
						jsonSchemaDescription: actionParamDescription,
					},
					"value": map[string]any{
						jsonSchemaType:        "number",
						jsonSchemaDescription: valueParamDescription,
					},
				},
				"required": []string{"device", "action"},
			},
		},
	}
}
