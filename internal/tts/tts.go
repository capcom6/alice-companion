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

	joined := strings.TrimSpace(strings.Join(mapStrings(sentences, strings.TrimSpace), " "))

	return truncateBounded(joined, maxTextBytes)
}

// ShapeForTTS renders plain text with Yandex-specific stress and pauses.
// Generic SSML tags are never emitted.
func ShapeForTTS(raw string) string {
	plain := PlainText(raw)
	if plain == "" {
		return ""
	}

	return shapeBounded(splitSentences(plain))
}

// shapeBounded joins shaped sentences with complete pause separators and stops
// before any separator or sentence that would cross maxTextBytes, so generated
// pause markup is never truncated mid-token.
func shapeBounded(sentences []string) string {
	const sep = " " + pauseMarkup + " "

	var builder strings.Builder

	for i, sentence := range sentences {
		shaped := shapeSentence(sentence)
		if i > 0 {
			if builder.Len()+len(sep) > maxTextBytes {
				break
			}

			builder.WriteString(sep)
		}

		if builder.Len()+len(shaped) > maxTextBytes {
			builder.WriteString(truncateBounded(shaped, maxTextBytes-builder.Len()))

			break
		}

		builder.WriteString(shaped)
	}

	return builder.String()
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
		mid := strings.Index(s, "](")
		if mid < 0 {
			break
		}

		// Pair this "](" with its own "[": walk back from the "]" and stop
		// at an earlier "]" so bracketed text such as "<[100]>" or "[a]"
		// is never consumed as the link's opening bracket.
		start := mid - 1
		for start >= 0 && s[start] != '[' && s[start] != ']' {
			start--
		}
		if start < 0 || s[start] != '[' {
			break
		}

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
		content := s[i+1 : i+end]
		if hasTagOpening(content) && isSSMLTag(content) {
			i += end + 1

			continue
		}
		builder.WriteByte(s[i])
		i++
	}

	return builder.String()
}

// hasTagOpening reports whether content starts with a syntactically valid tag
// opening: an optional "/" immediately followed by a tag-name letter. A space
// after "<" (as in "a < s and b > c") fails the check, so ordinary comparison
// text is never treated as a tag.
func hasTagOpening(content string) bool {
	content = strings.TrimPrefix(content, "/")
	if content == "" {
		return false
	}

	r := content[0]

	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isSSMLTag(tag string) bool {
	name := strings.TrimPrefix(strings.TrimSpace(tag), "/")
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return false
	}

	// Compare the tag name only, so attributes and closing slashes cannot
	// mask or unmask a supported tag (e.g. <speak version="1"> vs </speak>).
	name = strings.TrimSuffix(strings.ToLower(fields[0]), "/")
	switch name {
	case "speak", "break", "p", "s", "prosody", "emphasis", "say-as",
		"voice", "audio", "sub", "phoneme":
		return true
	default:
		return false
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

// stressForm returns the word with "+" marking the stressed vowel, as Yandex
// requires the marker immediately before that vowel.
func stressForm(word string) (string, bool) {
	switch word {
	case "привет":
		return "прив+ет", true
	case "здравствуйте":
		return "здр+авствуйте", true
	case "хорошо":
		return "хорош+о", true
	case "конечно":
		return "кон+ечно", true
	case "извините":
		return "извин+ите", true
	case "помощь":
		return "п+омощь", true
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

// truncateBounded caps s at limit bytes. When the cut lands inside a Yandex
// pause token such as "<[100]", the partial token is dropped instead of
// clipped, so the result never ends inside a pause token. A bare "<" outside
// pause-token syntax keeps the rune-safe cut.
func truncateBounded(s string, limit int) string {
	if len(s) <= limit {
		return s
	}

	cut := truncateUTF8(s, limit)
	lastOpen := strings.LastIndexByte(cut, '<')
	if lastOpen < 0 {
		return cut
	}

	tail := cut[lastOpen:]
	if strings.Contains(tail, ">") || !isPartialPauseToken(tail) {
		return cut
	}

	return strings.TrimSpace(cut[:lastOpen])
}

// isPartialPauseToken reports whether tail is the beginning of an
// unterminated Yandex pause token: "<[" followed by digits and an optional
// closing bracket, but no closing angle bracket yet.
func isPartialPauseToken(tail string) bool {
	if !strings.HasPrefix(tail, "<[") {
		return false
	}

	rest := strings.TrimSuffix(tail[2:], "]")
	if rest == "" {
		return true
	}

	return strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }) < 0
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
