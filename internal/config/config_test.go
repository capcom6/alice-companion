package config_test

import (
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAliceSharedSecretFromEnv(t *testing.T) {
	t.Setenv("ALICE__SHARED_SECRET", "env-secret")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, "env-secret", cfg.Alice.SharedSecret)
}

func TestAliceSharedSecretDefaultsToEmpty(t *testing.T) {
	t.Setenv("ALICE__SHARED_SECRET", "")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Empty(t, cfg.Alice.SharedSecret)
}

func TestLLMConfigFromEnv(t *testing.T) {
	t.Setenv("LLM__BASE_URL", "http://llm.local/v1")
	t.Setenv("LLM__MODEL", "test-model")
	t.Setenv("LLM__API_KEY", "sk-test-key")
	t.Setenv("LLM__TIMEOUT", "1500ms")
	t.Setenv("LLM__MAX_TOKENS", "96")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, "http://llm.local/v1", cfg.LLM.BaseURL)
	assert.Equal(t, "test-model", cfg.LLM.Model)
	assert.Equal(t, "sk-test-key", cfg.LLM.APIKey)
	assert.Equal(t, 1500*time.Millisecond, cfg.LLM.Timeout)
	assert.Equal(t, 96, cfg.LLM.MaxTokens)
}

func TestLLMConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	assert.Empty(t, cfg.LLM.BaseURL)
	assert.NotEmpty(t, cfg.LLM.Model)
	assert.Empty(t, cfg.LLM.APIKey)
	assert.Equal(t, 2500*time.Millisecond, cfg.LLM.Timeout)
	assert.Positive(t, cfg.LLM.MaxTokens)
}
