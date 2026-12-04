package tts_test

import (
	"strings"
	"testing"

	"github.com/capcom6/alice-companion/internal/tts"
	"github.com/stretchr/testify/assert"
)

func countSentences(s string) int {
	count := 0
	for _, r := range s {
		switch r {
		case '.', '!', '?', '…':
			count++
		}
	}

	return count
}

func TestPlainTextCapsSentences(t *testing.T) {
	t.Parallel()

	plain := tts.PlainText("Один. Два! Три? Четыре. Пять.")

	assert.LessOrEqual(t, countSentences(plain), tts.MaxSentences)
	assert.Contains(t, plain, "Один")
	assert.NotContains(t, plain, "Четыре")
	assert.NotContains(t, plain, "Пять")
}

func TestPlainTextStripsMarkdownAndGenericSSML(t *testing.T) {
	t.Parallel()

	in := "**Привет**, `мир` [ссылка](https://example.com) <speak><break/>Ещё</speak>"
	plain := tts.PlainText(in)

	assert.Contains(t, plain, "Привет")
	assert.Contains(t, plain, "Ещё")
	assert.NotContains(t, plain, "**")
	assert.NotContains(t, plain, "`")
	assert.NotContains(t, plain, "https://")
	assert.NotContains(t, plain, "[ссылка]")
	assert.NotContains(t, plain, "speak")
	assert.NotContains(t, plain, "break")
}

func TestPlainTextStripsSSMLTagsWithAttributes(t *testing.T) {
	t.Parallel()

	plain := tts.PlainText(`<speak version="1">Привет <say-as interpret-as="cardinal">12</say-as>.</speak>`)

	assert.Contains(t, plain, "Привет")
	assert.Contains(t, plain, "12")
	assert.NotContains(t, plain, "speak")
	assert.NotContains(t, plain, "say-as")
	assert.NotContains(t, plain, "<")
}

func TestSafeStripsAngleBrackets(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "Вы сказали: a b c", tts.Safe("Вы сказали: a <b> c"))
	assert.NotContains(t, tts.Safe("привет <speak> мир"), "<")
	assert.NotContains(t, tts.Safe("привет </speak> мир"), ">")
	assert.Empty(t, tts.Safe(""))
}

func TestShapeForTTSEmitsYandexMarkup(t *testing.T) {
	t.Parallel()

	shaped := tts.ShapeForTTS("Привет! Как дела? Алиса здесь.")

	assert.Contains(t, shaped, "+")
	assert.Contains(t, shaped, "sil <[200]>")
	assert.NotContains(t, shaped, "<speak")
	assert.NotContains(t, shaped, "<break")
	assert.LessOrEqual(t, countSentences(shaped), tts.MaxSentences)
}

func TestShapeForTTSPreservesExistingYandexPause(t *testing.T) {
	t.Parallel()

	shaped := tts.ShapeForTTS("Минуточку sil <[100]> я отвечу.")

	assert.Contains(t, shaped, "sil <[100]>")
}

func TestShapeForTTSDoesNotTruncateGeneratedPause(t *testing.T) {
	t.Parallel()

	// First sentence is 1017 bytes: adding the 13-byte pause separator would
	// cross the 1024-byte budget, so the separator must be skipped whole.
	shaped := tts.ShapeForTTS(strings.Repeat("a", 1016) + ". B.")

	assert.Equal(t, strings.Repeat("a", 1016)+".", shaped)
	assert.NotContains(t, shaped, "sil")
}

func TestPlainTextDoesNotClipExistingPauseToken(t *testing.T) {
	t.Parallel()

	// 1015 bytes plus " sil <[100]>." crosses the 1024-byte cap inside the
	// pause token; the partial token must be dropped, not clipped mid-token.
	plain := tts.PlainText(strings.Repeat("a", 1015) + " sil <[100]>.")

	assert.NotContains(t, plain, "<")
	assert.LessOrEqual(t, len(plain), 1024)
}

func TestShapeForTTSDoesNotClipExistingPauseToken(t *testing.T) {
	t.Parallel()

	// Stress insertion pushes the shaped text past the cap inside the pause
	// token; the partial token must be dropped, not clipped mid-token.
	shaped := tts.ShapeForTTS(strings.Repeat("a", 999) + " привет sil <[100]>.")

	assert.NotContains(t, shaped, "<")
	assert.LessOrEqual(t, len(shaped), 1024)
}

func TestPlainTextKeepsOrdinaryLessThan(t *testing.T) {
	t.Parallel()

	// A bare "<" comparison operator is not pause-token syntax: the rune-safe
	// cut is kept and the answer is not rolled back to before the operator.
	plain := tts.PlainText("1 < 2 " + strings.Repeat("a", 1100))

	assert.True(t, strings.HasPrefix(plain, "1 < 2 "))
	assert.Len(t, plain, 1024)
}

func TestShapeForTTSStressFormsWithAffixes(t *testing.T) {
	t.Parallel()

	shaped := tts.ShapeForTTS("Привет! Здравствуйте! Хорошо, конечно, извините, помощь.")

	// Yandex requires "+" immediately before the stressed vowel.
	assert.Contains(t, shaped, "Прив+ет!")
	assert.Contains(t, shaped, "Здр+авствуйте!")
	assert.Contains(t, shaped, "Хорош+о,")
	assert.Contains(t, shaped, "кон+ечно,")
	assert.Contains(t, shaped, "извин+ите,")
	assert.Contains(t, shaped, "п+омощь.")
	assert.NotContains(t, shaped, "<speak")
}

func TestPlainTextKeepsEarlierBracketsWhenStrippingLinks(t *testing.T) {
	t.Parallel()

	plain := tts.PlainText("[a] text [b](https://example.com)")

	assert.Contains(t, plain, "[a] text")
	assert.Contains(t, plain, "b")
	assert.NotContains(t, plain, "https://")
}

func TestPlainTextPreservesPauseMarkupBesideLinks(t *testing.T) {
	t.Parallel()

	plain := tts.PlainText("sil <[100]> [ссылка](https://example.com)")

	assert.Contains(t, plain, "sil <[100]>")
	assert.Contains(t, plain, "ссылка")
	assert.NotContains(t, plain, "https://")
}

func TestPlainTextKeepsComparisonText(t *testing.T) {
	t.Parallel()

	plain := tts.PlainText("a < s and b > c")

	assert.Equal(t, "a < s and b > c", plain)
}

func TestShapeForTTSInvariantsAcrossInputs(t *testing.T) {
	t.Parallel()

	inputs := []string{
		"Коротко.",
		"Первое предложение! Второе предложение? Третье. Четвёртое.",
		strings.Repeat("много слов ", 200),
	}

	for _, in := range inputs {
		shaped := tts.ShapeForTTS(in)
		assert.NotEmpty(t, shaped)
		assert.LessOrEqual(t, len(shaped), 1024)
		assert.NotContains(t, shaped, "**")
		assert.NotContains(t, shaped, "<speak")
		assert.NotContains(t, shaped, "<break")
	}
}

func TestShapeForTTSEmptyAndWhitespace(t *testing.T) {
	t.Parallel()

	assert.Empty(t, tts.ShapeForTTS(""))
	assert.Empty(t, tts.PlainText("   \n\t"))
}
