package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-core-fx/config"
)

type http struct {
	Address     string   `koanf:"address"`
	ProxyHeader string   `koanf:"proxy_header"`
	Proxies     []string `koanf:"proxies"`

	OpenAPI openAPIConfig `koanf:"openapi"`
}

type openAPIConfig struct {
	Enabled    bool   `koanf:"enabled"`
	PublicHost string `koanf:"public_host"`
	PublicPath string `koanf:"public_path"`
}

type httpClientConfig struct {
	ProxyURL            string              `koanf:"proxy_url"`
	Bypass              string              `koanf:"bypass"`
	Timeout             time.Duration       `koanf:"timeout"`
	MaxIdleConns        int                 `koanf:"max_idle_conns"`
	MaxIdleConnsPerHost int                 `koanf:"max_idle_conns_per_host"`
	IdleConnTimeout     time.Duration       `koanf:"idle_conn_timeout"`
	TLS                 httpClientTLSConfig `koanf:"tls"`
}

type httpClientTLSConfig struct {
	RootCAFile          string `koanf:"root_ca_file"`
	RootCAPEM           string `koanf:"root_ca_pem"`
	RootCAReplaceSystem bool   `koanf:"root_ca_replace_system"`
}

type databaseConfig struct {
	URL             string        `koanf:"url"`
	ConnMaxIdleTime time.Duration `koanf:"conn_max_idle_time"`
	ConnMaxLifetime time.Duration `koanf:"conn_max_lifetime"`
	MaxOpenConns    int           `koanf:"max_open_conns"`
	MaxIdleConns    int           `koanf:"max_idle_conns"`
}

type cacheConfig struct {
	URL           string        `koanf:"url"`
	SweepInterval time.Duration `koanf:"sweep_interval"`
}

type exampleConfig struct {
	Example string `koanf:"example"`
}

type aliceConfig struct {
	SharedSecret string `koanf:"shared_secret"`
}

type llmConfig struct {
	BaseURL   string        `koanf:"base_url"`
	Model     string        `koanf:"model"`
	APIKey    string        `koanf:"api_key"`
	Timeout   time.Duration `koanf:"timeout"`
	MaxTokens int           `koanf:"max_tokens"`
}

type iotConfig struct {
	Token   string        `koanf:"token"`
	Timeout time.Duration `koanf:"timeout"`
}

type chatConfig struct {
	Deadline       time.Duration `koanf:"deadline"`
	Name           string        `koanf:"name"`
	Prompt         string        `koanf:"prompt"`
	AllowedUserIDs []string      `koanf:"allowed_user_ids"`
}

type Config struct {
	HTTP       http             `koanf:"http"`
	HTTPClient httpClientConfig `koanf:"http_client"`
	Database   databaseConfig   `koanf:"database"`
	Cache      cacheConfig      `koanf:"cache"`

	Alice aliceConfig `koanf:"alice"`
	LLM   llmConfig   `koanf:"llm"`
	IOT   iotConfig   `koanf:"iot"`
	Chat  chatConfig  `koanf:"chat"`

	Example exampleConfig `koanf:"example"`
}

func Default() Config {
	//nolint:mnd // default values
	return Config{
		HTTP: http{
			Address:     "127.0.0.1:3000",
			ProxyHeader: "X-Forwarded-For",
			Proxies:     []string{},
			OpenAPI: openAPIConfig{
				Enabled:    true,
				PublicHost: "",
				PublicPath: "",
			},
		},
		HTTPClient: httpClientConfig{
			ProxyURL:            "",
			Bypass:              "",
			Timeout:             0,
			MaxIdleConns:        0,
			MaxIdleConnsPerHost: 0,
			IdleConnTimeout:     0,
			TLS: httpClientTLSConfig{
				RootCAFile:          "",
				RootCAPEM:           "",
				RootCAReplaceSystem: false,
			},
		},
		Database: databaseConfig{
			URL:             "sqlite://data/alice-companion.db",
			ConnMaxIdleTime: 0,
			ConnMaxLifetime: 0,
			MaxOpenConns:    1,
			MaxIdleConns:    0,
		},

		Cache: cacheConfig{
			URL:           "memory://",
			SweepInterval: time.Minute,
		},

		Alice: aliceConfig{
			SharedSecret: "",
		},

		LLM: llmConfig{
			BaseURL:   "",
			Model:     "gpt-4o-mini",
			APIKey:    "",
			Timeout:   2500 * time.Millisecond,
			MaxTokens: 160,
		},

		IOT: iotConfig{
			Token:   "",
			Timeout: 750 * time.Millisecond,
		},

		Chat: chatConfig{
			Deadline:       2800 * time.Millisecond,
			Name:           "Алиса",
			Prompt:         "",
			AllowedUserIDs: []string{},
		},

		Example: exampleConfig{
			Example: "example",
		},
	}
}

func New() (Config, error) {
	cfg := Default()

	options := []config.Option{}
	if yamlPath := os.Getenv("CONFIG_PATH"); yamlPath != "" {
		options = append(options, config.WithLocalYAML(yamlPath))
	}

	if err := config.Load(&cfg, options...); err != nil {
		return Config{}, fmt.Errorf("failed to load config: %w", err)
	}

	cfg.Chat.AllowedUserIDs = splitAllowedUserIDs(cfg.Chat.AllowedUserIDs)

	return cfg, nil
}

// splitAllowedUserIDs applies the legacy comma-and-trim parse to the loaded
// allowlist: the env loader lifts a scalar string into a one-element slice
// without splitting, so each element is split on commas, trimmed and emptied
// entries are dropped. An empty result fails closed.
func splitAllowedUserIDs(raw []string) []string {
	ids := make([]string, 0, len(raw))

	for _, entry := range raw {
		for part := range strings.SplitSeq(entry, ",") {
			if id := strings.TrimSpace(part); id != "" {
				ids = append(ids, id)
			}
		}
	}

	return ids
}
