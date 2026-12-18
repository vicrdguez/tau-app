package app

// A missing name or first-input label does not tell a reader whether the
// conversation has messages. Its transcript shows availability separately.
func readerConversationTitle(text string, placeholder bool) string {
	if placeholder || text == "" {
		return "Untitled conversation"
	}
	return text
}
