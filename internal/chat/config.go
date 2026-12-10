package chat

import "time"

// Config holds the chat pipeline timing and persona settings.
type Config struct {
	Deadline time.Duration
	Name     string
	Prompt   string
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
