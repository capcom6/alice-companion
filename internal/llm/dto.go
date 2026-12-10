package llm

// Message is one turn in a chat completion prompt.
type Message struct {
	Role    string
	Content string
}
