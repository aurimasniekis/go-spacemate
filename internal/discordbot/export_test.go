package discordbot

import "time"

// Patience shortens the times, from the next connection on.
func (b *Bot) Patience(quiet, refused, giveUp time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quiet, b.refused, b.giveUp = quiet, refused, giveUp
}
