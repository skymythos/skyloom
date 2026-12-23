package smartapproval

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

func parseVerdict(text string) (Decision, error) {
	cleaned := stripThinkingBlocks(text)
	candidates := extractJSONCandidates(cleaned)
	if len(candidates) == 0 {
		return Decision{Outcome: OutcomeAsk}, errors.New("classifier did not return JSON")
	}
	var lastErr error
	for _, candidate := range slices.Backward(candidates) {
		decision, err := decodeVerdictCandidate(candidate)
		if err == nil {
			return decision, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("classifier did not return JSON")
	}
	return Decision{Outcome: OutcomeAsk}, lastErr
}

func decodeVerdictCandidate(candidate string) (Decision, error) {
	var verdict classifierVerdict
	if err := json.Unmarshal([]byte(candidate), &verdict); err != nil {
		return Decision{Outcome: OutcomeAsk}, err
	}
	if verdict.Risk != "low" && verdict.Risk != "medium" && verdict.Risk != "high" {
		return Decision{Outcome: OutcomeAsk}, errors.New("invalid classifier risk")
	}
	if verdict.Decision != "allow" && verdict.Decision != "ask" {
		return Decision{Outcome: OutcomeAsk}, errors.New("invalid classifier decision")
	}
	reason := sanitizeReason(verdict.Reason)
	if verdict.Risk == "high" || verdict.Decision == "ask" {
		return Decision{Outcome: OutcomeAsk, Risk: verdict.Risk, Reason: reason}, nil
	}
	return Decision{Outcome: OutcomeAllow, Risk: verdict.Risk, Reason: reason}, nil
}

func stripThinkingBlocks(text string) string {
	result := text
	for {
		lower := strings.ToLower(result)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		endRel := strings.Index(lower[start+len("<think>"):], "</think>")
		if endRel < 0 {
			result = result[:start]
			break
		}
		end := start + len("<think>") + endRel + len("</think>")
		result = result[:start] + " " + result[end:]
	}
	return strings.TrimSpace(result)
}

type jsonBraceScanner struct {
	depth    int
	start    int
	inString bool
	escaped  bool
}

func (s *jsonBraceScanner) step(text string, idx int) (string, bool) {
	ch := text[idx]
	if s.inString {
		s.stepString(ch)
		return "", false
	}
	switch ch {
	case '"':
		s.inString = true
	case '{':
		if s.depth == 0 {
			s.start = idx
		}
		s.depth++
	case '}':
		return s.closeBrace(text, idx)
	}
	return "", false
}

func (s *jsonBraceScanner) stepString(ch byte) {
	if s.escaped {
		s.escaped = false
		return
	}
	if ch == '\\' {
		s.escaped = true
		return
	}
	if ch == '"' {
		s.inString = false
	}
}

func (s *jsonBraceScanner) closeBrace(text string, idx int) (string, bool) {
	if s.depth == 0 {
		return "", false
	}
	s.depth--
	if s.depth > 0 || s.start < 0 {
		return "", false
	}
	candidate := text[s.start : idx+1]
	s.start = -1
	return candidate, true
}

func extractJSONCandidates(text string) []string {
	var candidates []string
	scanner := jsonBraceScanner{start: -1}
	for i := 0; i < len(text); i++ {
		if candidate, ok := scanner.step(text, i); ok {
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}
