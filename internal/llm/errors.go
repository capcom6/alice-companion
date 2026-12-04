package llm

import "errors"

// ErrUnavailable signals that no LLM completion could be obtained in time.
var ErrUnavailable = errors.New("llm unavailable")
