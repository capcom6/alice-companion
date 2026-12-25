package llm

// Message is one turn in a chat completion prompt.
type Message struct {
	Role    string
	Content string
}

// Tool is one function tool offered to the model on every request.
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// ToolCall is one function call the model asked the host to execute.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// Completion is one model response: plain text, tool calls, or both.
type Completion struct {
	Content   string
	ToolCalls []ToolCall
}
