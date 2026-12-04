package llm

import "time"

// Config holds the OpenAI-compatible chat completion settings.
type Config struct {
	BaseURL   string
	Model     string
	APIKey    string
	Timeout   time.Duration
	MaxTokens int
}
