package config_test

import (
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/chat"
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

func TestIOTConfigFromEnv(t *testing.T) {
	t.Setenv("IOT__TOKEN", "y0-env-token")
	t.Setenv("IOT__TIMEOUT", "900ms")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, "y0-env-token", cfg.IOT.Token)
	assert.Equal(t, 900*time.Millisecond, cfg.IOT.Timeout)
}

func TestIOTConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	assert.Empty(t, cfg.IOT.Token)
	assert.Equal(t, 750*time.Millisecond, cfg.IOT.Timeout)
}

func TestAllowedUserIDsFromEnv(t *testing.T) {
	t.Setenv("CHAT__ALLOWED_USER_IDS", `["user-a", "user-b"]`)

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, []string{"user-a", "user-b"}, cfg.Chat.AllowedUserIDs)
}

// TestAllowedUserIDsFromEmptyEnv pins the fail-closed boundary honestly: with
// the post-split helper gone, the stock loader lifts an empty env value into
// a one-element slice holding the empty string. That is still fail-closed at
// the chat boundary - Allows("") is false by the empty-userID guard and no
// real user ID equals "" - so the allowlist denies everyone. Unset and the
// JSON empty array stay truly empty.
func TestAllowedUserIDsFromEmptyEnv(t *testing.T) {
	t.Setenv("CHAT__ALLOWED_USER_IDS", "")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, []string{""}, cfg.Chat.AllowedUserIDs)
	chatCfg := chat.NewConfig(cfg.Chat.Deadline, cfg.Chat.Name, cfg.Chat.Prompt, cfg.Chat.AllowedUserIDs)
	assert.False(t, chatCfg.Allows(""))
	assert.False(t, chatCfg.Allows("user-a"))
	assert.False(t, chatCfg.Allows("user-b"))
}

func TestAllowedUserIDsFromEmptyJSONArray(t *testing.T) {
	t.Setenv("CHAT__ALLOWED_USER_IDS", `[]`)

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Empty(t, cfg.Chat.AllowedUserIDs)
	chatCfg := chat.NewConfig(cfg.Chat.Deadline, cfg.Chat.Name, cfg.Chat.Prompt, cfg.Chat.AllowedUserIDs)
	assert.False(t, chatCfg.Allows("user-a"))
}

func TestAllowedUserIDsDefaultsToEmpty(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	assert.Empty(t, cfg.Chat.AllowedUserIDs)
	assert.Empty(t, cfg.Alice.SharedSecret)
}

func TestChatConfigFromEnv(t *testing.T) {
	t.Setenv("CHAT__DEADLINE", "2500ms")
	t.Setenv("CHAT__NAME", "Бот")
	t.Setenv("CHAT__PROMPT", "custom prompt")

	cfg, err := config.New()
	require.NoError(t, err)

	assert.Equal(t, 2500*time.Millisecond, cfg.Chat.Deadline)
	assert.Equal(t, "Бот", cfg.Chat.Name)
	assert.Equal(t, "custom prompt", cfg.Chat.Prompt)
}

func TestChatConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	assert.Equal(t, 2800*time.Millisecond, cfg.Chat.Deadline)
	assert.Equal(t, "Алиса", cfg.Chat.Name)
	assert.Empty(t, cfg.Chat.Prompt)
}

func TestDatabaseMaxOpenConnsDefaultsToOne(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	assert.Equal(t, 1, cfg.Database.MaxOpenConns)
}
