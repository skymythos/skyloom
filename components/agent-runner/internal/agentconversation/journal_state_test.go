package agentconversation

func (b *journalBinding) failure() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.poisoned
}
