package chat

import (
	"slices"
	"time"
)

// Config is the rich chat policy value: request timing, the precomputed
// persona system message and the IoT tool allowlist.
type Config struct {
	Deadline time.Duration
	// Persona is the precomputed system message: a non-empty prompt is used
	// verbatim, otherwise the default template is built around the name.
	Persona string
	// Allowed lists privileged user identities allowed to reach the IoT tool
	// path. Empty fails closed: IoT tools stay disabled for everyone while
	// greeting, echo and chat keep working.
	Allowed []string
}

// NewConfig builds the chat policy value, rendering Persona once: a
// non-empty prompt is used verbatim, otherwise personaTemplate builds the
// default system message around name. allowed is taken as the already
// parsed allowlist.
func NewConfig(deadline time.Duration, name, prompt string, allowed []string) Config {
	persona := prompt
	if persona == "" {
		persona = personaTemplate(name)
	}

	return Config{
		Deadline: deadline,
		Persona:  persona,
		Allowed:  allowed,
	}
}

// Allows reports whether userID may take the IoT tool path. It fails
// closed: an empty allowlist or an empty userID is never allowed.
func (c Config) Allows(userID string) bool {
	if userID == "" {
		return false
	}

	return slices.Contains(c.Allowed, userID)
}

// requestDeadline is the outer per-request guard, leaving margin under the
// 4.5 s Alice cutoff.
const requestDeadline = 3 * time.Second

// personaTemplate builds the default system message around the persona name.
func personaTemplate(name string) string {
	return "Ты " + name + ", дружелюбный голосовой помощник. " +
		"Отвечай по-русски, коротко и простыми предложениями (не больше трёх). " +
		"Не используй Markdown, обычный SSML или технические термины. " +
		"Если не знаешь ответ, честно скажи об этом."
}
