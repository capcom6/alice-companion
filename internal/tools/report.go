package tools

import (
	"errors"
	"fmt"
	"strings"

	"github.com/capcom6/alice-companion/internal/iot"
)

const (
	unknownStepName     = "запрос"
	unknownActionReason = "действие не поддерживается"
	unknownDeviceReason = "устройство не найдено"
	unknownToolReason   = "неизвестная команда"
	invalidValueReason  = "недопустимое значение"
	unparsableReason    = "не удалось разобрать команду"
	platformReason      = "ошибка платформы"
	timeoutReason       = "истекло время ожидания"
	unauthorizedReason  = "нет доступа к дому"
	internalReason      = "внутренняя ошибка платформы"
	unreachableReason   = "устройство недоступно"
	modeReason          = "недоступно в текущем режиме"

	doneReportPrefix       = "Готово: "
	failedReportPrefix     = "Не удалось: "
	mixedReportErrorPrefix = ". Ошибки: "

	turnOnPhrase  = "включение"
	turnOffPhrase = "выключение"

	brightnessPhraseFmt = "яркость %d"
	reportItemSeparator = "; "
)

// stepResult is one action step ready for the deterministic spoken report.
type stepResult struct {
	name    string
	phrase  string
	status  iot.ActionStatus
	errText string
}

// unknownToolNameStep shapes the ERROR step for a tool call whose function
// name is not the control-device tool: a spoken reason and no platform call.
func unknownToolNameStep() stepResult {
	return stepResult{
		name:    unknownStepName,
		phrase:  "",
		status:  iot.ActionStatusError,
		errText: unknownToolReason,
	}
}

// actionErrPhrase maps a platform action_result error code onto spoken Russian.
func actionErrPhrase(code string) string {
	switch code {
	case iot.CodeDeviceUnreachable:
		return unreachableReason
	case iot.CodeInvalidAction:
		return unknownActionReason
	case iot.CodeInvalidValue:
		return invalidValueReason
	case iot.CodeNotSupportedInCurrentMode:
		return modeReason
	case iot.CodeInternalError:
		return internalReason
	default:
		return platformReason
	}
}

// platformErrPhrase maps a transport or status failure onto spoken Russian.
func platformErrPhrase(err error) string {
	switch {
	case errors.Is(err, iot.ErrTimeout):
		return timeoutReason
	case errors.Is(err, iot.ErrUnauthorized):
		return unauthorizedReason
	case errors.Is(err, iot.ErrNotFound):
		return unknownDeviceReason
	default:
		return platformReason
	}
}

// actionPhraseFor renders the spoken noun for one executed action.
func actionPhraseFor(spec actionSpec, value any) string {
	if spec.numeric {
		if number, ok := value.(float64); ok {
			return fmt.Sprintf(brightnessPhraseFmt, int(number))
		}

		return spec.instance
	}

	if spec.onValue {
		return turnOnPhrase
	}

	return turnOffPhrase
}

// buildActionReport renders the deterministic post-action speech per D9-B:
// DONE and ERROR steps are named from the action result payload, in a
// TTS-safe template with no model round trip.
func buildActionReport(results []stepResult) string {
	done := make([]string, 0, len(results))
	failed := make([]string, 0, len(results))

	for _, result := range results {
		if result.status == iot.ActionStatusDone {
			done = append(done, result.name+" - "+result.phrase)

			continue
		}

		reason := result.errText
		if reason == "" {
			reason = platformReason
		}
		failed = append(failed, result.name+" - "+reason)
	}

	switch {
	case len(failed) == 0:
		return doneReportPrefix + strings.Join(done, reportItemSeparator) + "."
	case len(done) == 0:
		return failedReportPrefix + strings.Join(failed, reportItemSeparator) + "."
	default:
		return doneReportPrefix + strings.Join(done, reportItemSeparator) +
			mixedReportErrorPrefix + strings.Join(failed, reportItemSeparator) + "."
	}
}
