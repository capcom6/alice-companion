package iot

import "time"

// Config holds the Yandex Smart Home user-app client settings.
type Config struct {
	Token   string
	Timeout time.Duration
}
