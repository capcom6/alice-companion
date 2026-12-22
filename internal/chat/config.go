package chat

import "time"

// Config holds the chat pipeline timing, persona and IoT tool guard settings.
type Config struct {
	Deadline time.Duration
	Name     string
	Prompt   string
	// AllowedUserIDs is a comma-separated list of privileged user identities
	// allowed to reach the IoT tool path. Empty fails closed: IoT tools stay
	// disabled for everyone while greeting, echo and chat keep working.
	AllowedUserIDs string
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
