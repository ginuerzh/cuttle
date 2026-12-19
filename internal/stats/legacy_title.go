package stats

import (
	"regexp"
	"strings"
)

var (
	legacyExtremelyBlockPattern = regexp.MustCompile(`(?is)<extremely[_-]important\b[^>]*>.*</extremely[_-]important>`)
	legacyTrailingTagFragment   = regexp.MustCompile(`(?is)\s*</[A-Za-z][A-Za-z0-9:_-]*\s*…?$`)
)

// migrateLegacyConversationTitles repairs titles persisted before synthetic
// client prompt wrappers were understood. Wrapped titles are unwrapped when
// they still carry the embedded user message; truncated synthetic prompts and
// compaction summaries are cleared so the next real turn can refill them.
func (s *Store) migrateLegacyConversationTitles() error {
	rows, err := s.db.Query(`SELECT conversation_id, title FROM conversations WHERE title != ''`)
	if err != nil {
		return err
	}
	type update struct {
		id    string
		title string
	}
	var updates []update
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			rows.Close()
			return err
		}
		if clean := cleanLegacyConversationTitle(title); clean != title {
			updates = append(updates, update{id: id, title: clean})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE conversations SET title = ? WHERE conversation_id = ?`, u.title, u.id); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func cleanLegacyConversationTitle(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "this session is being continued from a previous conversation"),
		strings.HasPrefix(lower, "[compressed conversation section]"):
		return ""
	case strings.HasPrefix(lower, "here is the first message of the conversation:"):
		return cleanLegacyInnerTitle(legacyTagContent(trimmed, "<message>", "</message>"))
	case strings.HasPrefix(lower, "here is the conversation so far:"):
		return ""
	case strings.HasPrefix(lower, "<session>"):
		return cleanLegacyInnerTitle(legacyTagContent(trimmed, "<session>", "</session>"))
	case strings.HasPrefix(lower, "<command-args>"):
		trimmed = strings.ReplaceAll(trimmed, "<command-args>", "")
		trimmed = strings.ReplaceAll(trimmed, "</command-args>", "")
		return strings.TrimSpace(trimmed)
	case strings.HasPrefix(lower, "<extremely_important"),
		strings.HasPrefix(lower, "<extremely-important"):
		return cleanLegacyInnerTitle(stripLegacyExtremelyBlocks(trimmed))
	}
	return trimmed
}

func cleanLegacyInnerTitle(text string) string {
	text = trimLegacyTitleInstruction(strings.TrimSpace(text))
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "<extremely_important") || strings.HasPrefix(lower, "<extremely-important") {
		text = stripLegacyExtremelyBlocks(text)
	}
	text = legacyTrailingTagFragment.ReplaceAllString(strings.TrimSpace(text), "")
	return strings.TrimSpace(text)
}

func legacyTagContent(text, open, close string) string {
	lower := strings.ToLower(text)
	start := strings.Index(lower, open)
	if start < 0 {
		return ""
	}
	rest := text[start+len(open):]
	restLower := strings.ToLower(rest)
	if end := strings.Index(restLower, close); end >= 0 {
		return strings.TrimSpace(rest[:end])
	}
	return trimLegacyTitleInstruction(rest)
}

func trimLegacyTitleInstruction(text string) string {
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"reply with only the title",
		"reply with only a different title",
		"write the title in the predominant language",
	} {
		if idx := strings.Index(lower, marker); idx >= 0 {
			text = text[:idx]
			lower = strings.ToLower(text)
		}
	}
	return strings.TrimSpace(text)
}

func stripLegacyExtremelyBlocks(text string) string {
	text = strings.TrimSpace(legacyExtremelyBlockPattern.ReplaceAllString(text, " "))
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "<extremely_important") || strings.HasPrefix(lower, "<extremely-important") {
		return ""
	}
	return strings.TrimSpace(text)
}
