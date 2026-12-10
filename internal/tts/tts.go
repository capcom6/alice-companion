// Package tts shapes plain dialog text into Yandex-specific TTS markup and
// strips characters that would open markup by accident.
package tts

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxSentences caps verbose LLM answers.
	MaxSentences = 3
	maxTextBytes = 1024

	pauseMarkup = "sil <[200]>"
)

// Safe removes characters that would open TTS markup while keeping the
// echoed user phrase otherwise intact.
func Safe(text string) string {
	text = strings.ReplaceAll(text, "<", "")
	return strings.ReplaceAll(text, ">", "")
}

// PlainText removes markdown and generic SSML and caps the sentence count.
func PlainText(raw string) string {
	text := stripSSML(stripMarkdown(raw))
	sentences := splitSentences(text)
	if len(sentences) > MaxSentences {
		sentences = sentences[:MaxSentences]
	}

	return truncateUTF8(strings.TrimSpace(strings.Join(mapStrings(sentences, strings.TrimSpace), " ")), maxTextBytes)
}

// ShapeForTTS renders plain text with Yandex-specific stress and pauses.
// Generic SSML tags are never emitted.
func ShapeForTTS(raw string) string {
	plain := PlainText(raw)
	if plain == "" {
		return ""
	}

	shaped := strings.Join(mapStrings(splitSentences(plain), shapeSentence), " "+pauseMarkup+" ")

	return truncateUTF8(shaped, maxTextBytes)
}

func shapeSentence(sentence string) string {
	words := strings.Split(strings.TrimSpace(sentence), " ")

	return strings.Join(mapStrings(words, shapeWord), " ")
}

func stripMarkdown(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "# ", "")

	for {
		start := strings.Index(s, "[")
		if start < 0 {
			break
		}
		mid := strings.Index(s[start:], "](")
		if mid < 0 {
			break
		}
		mid += start
		end := strings.Index(s[mid+2:], ")")
		if end < 0 {
			break
		}
		end += mid + len("](")
		s = s[:start] + s[start+1:mid] + s[end+1:]
	}

	return s
}

func stripSSML(s string) string {
	var builder strings.Builder

	for i := 0; i < len(s); {
		if s[i] != '<' {
			builder.WriteByte(s[i])
			i++

			continue
		}
		end := strings.IndexByte(s[i:], '>')
		if end < 0 {
			builder.WriteByte(s[i])
			i++

			continue
		}
		tag := strings.ToLower(strings.TrimSpace(s[i+1 : i+end]))
		if isSSMLTag(tag) {
			i += end + 1

			continue
		}
		builder.WriteByte(s[i])
		i++
	}

	return builder.String()
}

func isSSMLTag(tag string) bool {
	switch tag {
	case "speak", "/speak", "break", "break/", "p", "/p", "s", "/s",
		"prosody", "/prosody", "emphasis", "/emphasis":
		return true
	default:
		return strings.HasPrefix(tag, "break ") ||
			strings.HasPrefix(tag, "prosody ") ||
			strings.HasPrefix(tag, "emphasis ")
	}
}

func splitSentences(s string) []string {
	sentences := make([]string, 0, MaxSentences+1)
	var current strings.Builder

	for _, r := range s {
		current.WriteRune(r)
		if isSentenceEnd(r) {
			sentences = append(sentences, current.String())
			current.Reset()
		}
	}
	if strings.TrimSpace(current.String()) != "" {
		sentences = append(sentences, current.String())
	}

	return sentences
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '…':
		return true
	default:
		return false
	}
}

func shapeWord(word string) string {
	if strings.Contains(word, "<") {
		return word
	}

	lead, core, trail := splitAffixes(word)
	if core == "" {
		return word
	}

	stressed, ok := stressForm(strings.ToLower(core))
	if !ok {
		return word
	}
	idx := strings.Index(stressed, "+")
	if idx < 0 || idx > len(core) {
		return word
	}

	return lead + core[:idx] + "+" + core[idx:] + trail
}

func stressForm(word string) (string, bool) {
	switch word {
	case "привет":
		return "при+вет", true
	case "здравствуйте":
		return "здра+вствуйте", true
	case "хорошо":
		return "хоро+шо", true
	case "конечно":
		return "коне+чно", true
	case "извините":
		return "изви+ните", true
	case "помощь":
		return "по+мощь", true
	default:
		return "", false
	}
}

func splitAffixes(word string) (string, string, string) {
	start := strings.IndexFunc(word, unicode.IsLetter)
	if start < 0 {
		return "", word, ""
	}
	last := strings.LastIndexFunc(word, unicode.IsLetter)
	_, size := utf8.DecodeRuneInString(word[last:])
	after := last + size

	return word[:start], word[start:after], word[after:]
}

func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}

	return s[:cut]
}

func mapStrings(values []string, fn func(string) string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, fn(value))
	}

	return out
}
