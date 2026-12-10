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

func TestShapeForTTSStressFormsWithAffixes(t *testing.T) {
	t.Parallel()

	shaped := tts.ShapeForTTS("Здравствуйте! Хорошо, конечно, извините, помощь.")

	assert.Contains(t, shaped, "Здра+вствуйте!")
	assert.Contains(t, shaped, "Хоро+шо,")
	assert.Contains(t, shaped, "коне+чно,")
	assert.Contains(t, shaped, "изви+ните,")
	assert.Contains(t, shaped, "по+мощь.")
	assert.NotContains(t, shaped, "<speak")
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
