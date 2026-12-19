package rewriter

import (
	"encoding/json"
	"regexp"
	"strings"
)

const maxConversationTitleRunes = 120

var (
	xmlNoisePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<system-reminder\b[^>]*>.*?</system-reminder>`),
		regexp.MustCompile(`(?is)<ide_opened_file\b[^>]*>.*?</ide_opened_file>`),
		regexp.MustCompile(`(?is)<ide_selection\b[^>]*>.*?</ide_selection>`),
		regexp.MustCompile(`(?is)<command-name\b[^>]*>.*?</command-name>`),
		regexp.MustCompile(`(?is)<command-message\b[^>]*>.*?</command-message>`),
		regexp.MustCompile(`(?is)<local-command-stdout\b[^>]*>.*?</local-command-stdout>`),
		regexp.MustCompile(`(?is)<extremely[_-]important\b[^>]*>.*</extremely[_-]important>`),
		regexp.MustCompile(`(?is)</?command-args\b[^>]*>`),
	}
	secretBearerPattern = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-+/=]{8,}`)
	secretTokenPattern  = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_\-]{12,}|gh[pousr]_[A-Za-z0-9_]{12,}|AIza[0-9A-Za-z_\-]{20,})`)

	opencodeFirstMessagePrefix = "here is the first message of the conversation:"
	opencodeConversationPrefix = "here is the conversation so far:"
	opencodeMessagePattern     = regexp.MustCompile(`(?is)<message\b[^>]*>(.*?)</message>`)
	titlePromptMarkers         = []string{
		"reply with only the title",
		"reply with only a different title",
		"write the title in the predominant language of the session",
	}
	sessionWrapperPattern = regexp.MustCompile(`(?is)<session\b[^>]*>(.*?)</session>`)
	// Compaction continuation turns are agent-generated summaries, not user
	// prompts, so their text must never become a conversation title.
	compactionContinuationPrefixes = []string{
		"this session is being continued from a previous conversation",
		"[compressed conversation section]",
	}
)

type titleRequestEnvelope struct {
	Messages []titleMessage  `json:"messages"`
	Input    json.RawMessage `json:"input"`
	Contents []geminiContent `json:"contents"`
}

type titleMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type titleContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

// extractConversationTitle extracts a single-line, redacted, bounded title from
// the first user turn of an LLM request body across Anthropic Messages, OpenAI
// Chat, OpenAI Responses, and Gemini request shapes.
func extractConversationTitle(uri string, body []byte) string {
	if len(body) == 0 || isCountTokensURI(uri) {
		return ""
	}
	var env titleRequestEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}

	if title := firstUserTitleFromMessages(env.Messages); title != "" {
		return title
	}
	if title := firstUserTitleFromInput(env.Input); title != "" {
		return title
	}
	if title := firstUserTitleFromGemini(env.Contents); title != "" {
		return title
	}
	return ""
}

func firstUserTitleFromMessages(msgs []titleMessage) string {
	for _, m := range msgs {
		if !strings.EqualFold(strings.TrimSpace(m.Role), "user") {
			continue
		}
		// Skip known synthetic user turns (compaction continuations, title
		// generation prompts) and continue to the first real user turn.
		if title := cleanFirstContent(m.Content); title != "" {
			return title
		}
	}
	return ""
}

func firstUserTitleFromInput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return cleanTitleText(s)
	}
	var msgs []titleMessage
	if err := json.Unmarshal(raw, &msgs); err == nil {
		return firstUserTitleFromMessages(msgs)
	}
	return ""
}

func firstUserTitleFromGemini(contents []geminiContent) string {
	for _, c := range contents {
		role := strings.TrimSpace(c.Role)
		if role != "" && !strings.EqualFold(role, "user") {
			continue
		}
		for _, p := range c.Parts {
			if title := cleanTitleText(p.Text); title != "" {
				return title
			}
		}
	}
	return ""
}

func cleanFirstContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return cleanTitleText(s)
	}
	var blocks []titleContentBlock
	if err := json.Unmarshal(raw, &blocks); err == nil {
		for _, b := range blocks {
			typ := strings.ToLower(strings.TrimSpace(b.Type))
			if typ != "" && typ != "text" && typ != "input_text" {
				continue
			}
			if title := cleanTitleText(b.Text); title != "" {
				return title
			}
		}
	}
	return ""
}

func cleanTitleText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	s, keep := unwrapSyntheticTitlePrompt(raw)
	if !keep || strings.TrimSpace(s) == "" {
		return ""
	}
	for _, re := range xmlNoisePatterns {
		s = re.ReplaceAllString(s, " ")
	}
	s = secretBearerPattern.ReplaceAllString(s, "Bearer [REDACTED]")
	s = secretTokenPattern.ReplaceAllString(s, "[REDACTED]")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > maxConversationTitleRunes {
		return string(runes[:maxConversationTitleRunes-1]) + "…"
	}
	return s
}

// unwrapSyntheticTitlePrompt recognizes agent-generated prompts that are not
// user conversation turns: title-generation requests and compaction
// continuations. Title-generation prompts embed the real first message inside
// <message> or <session>, which is returned; prompts without such a wrapper and
// compaction continuations report keep=false so the caller skips the turn.
func unwrapSyntheticTitlePrompt(raw string) (text string, keep bool) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)

	for _, prefix := range compactionContinuationPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return "", false
		}
	}

	isTitlePrompt := false
	if strings.HasPrefix(lower, opencodeFirstMessagePrefix) || strings.HasPrefix(lower, opencodeConversationPrefix) {
		isTitlePrompt = true
	}
	if !isTitlePrompt {
		for _, marker := range titlePromptMarkers {
			if strings.Contains(lower, marker) {
				isTitlePrompt = true
				break
			}
		}
	}
	if !isTitlePrompt {
		return raw, true
	}

	if m := opencodeMessagePattern.FindStringSubmatch(trimmed); m != nil {
		return m[1], true
	}
	if m := sessionWrapperPattern.FindStringSubmatch(trimmed); m != nil {
		return m[1], true
	}
	return "", false
}
