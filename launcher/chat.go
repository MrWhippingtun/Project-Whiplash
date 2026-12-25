package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Text chat during online matches. Messages go straight between the players
// (through the room owner in bigger rooms) and are filtered on arrival, so a
// changed copy of the game can't get around the filter.

const chatMax = 80

// cleanChat keeps plain text and stars out swearing and slurs.
func cleanChat(s string) string {
	s = strings.Map(func(c rune) rune {
		if c >= 32 && c < 127 && c != '\\' && c != '|' {
			return c
		}
		return -1
	}, s)
	s = strings.TrimSpace(s[:min(len(s), chatMax)])
	words := strings.Fields(s)
	for i := 0; i < len(words); i++ {
		// letters spelled out one by one count as one word
		j, run := i, ""
		for j < len(words) && len(words[j]) == 1 {
			run += words[j]
			j++
		}
		if len(run) > 2 && rudeName(run) {
			for ; i < j; i++ {
				words[i] = "*"
			}
			i--
			continue
		}
		if rudeName(strings.Trim(words[i], ".,!?;:'\"()")) {
			words[i] = strings.Repeat("*", len(words[i]))
		}
	}
	return strings.Join(words, " ")
}

// chatIn shows one line in the running game.
func (a *app) chatIn(name, text string) {
	text = cleanChat(text)
	if text == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(a.chatAt) < 300*time.Millisecond && len(a.chat) > 0 {
		return // flooding
	}
	a.chatAt = time.Now()
	a.chatN++
	a.chat = append(a.chat, name+": "+text)
	a.chat = a.chat[max(0, len(a.chat)-3):]
	f := filepath.Join(a.dir, "save", "online", "chat.txt")
	b := "id=" + itoa(a.chatN) + "\n" + strings.Join(a.chat, "\n") + "\nend\n"
	if os.WriteFile(f+".tmp", []byte(b), 0o644) != nil {
		return
	}
	for i := 0; i < 20 && os.Rename(f+".tmp", f) != nil; i++ {
		time.Sleep(3 * time.Millisecond)
	}
}
