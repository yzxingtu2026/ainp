package einoadapter

import (
	"regexp"
	"strings"
)

// Recognize complete envelopes only. Parameter bodies are opaque model text:
// nothing here constructs tool arguments or resolves a tool name.
var (
	qwenFunction    = regexp.MustCompile(`^<function=[A-Za-z0-9_.:-]+>`)
	qwenParameter   = regexp.MustCompile(`^<parameter=[A-Za-z0-9_.:-]+>`)
	invokeFunction  = regexp.MustCompile(`^<invoke\s+name\s*=\s*(?:"[A-Za-z0-9_.:-]+"|'[A-Za-z0-9_.:-]+')\s*>`)
	invokeParameter = regexp.MustCompile(`^<parameter\s+name\s*=\s*(?:"[A-Za-z0-9_.:-]+"|'[A-Za-z0-9_.:-]+')\s*>`)
)

// IsTextToolCall reports whether the entire answer consists of Qwen or
// Anthropic textual tool calls. Code fences, surrounding prose and partial
// envelopes are ordinary text.
func IsTextToolCall(text string) bool {
	rest := strings.TrimSpace(text)
	if rest == "" {
		return false
	}
	for rest != "" {
		var ok bool
		switch {
		case strings.HasPrefix(rest, "<tool_call>"):
			rest = strings.TrimSpace(rest[len("<tool_call>"):])
			rest, ok = consumeTextFunction(rest, qwenFunction, qwenParameter, "</function>")
			if !ok {
				return false
			}
			rest, ok = strings.CutPrefix(rest, "</tool_call>")
		case strings.HasPrefix(rest, "<function_calls>"):
			rest = strings.TrimSpace(rest[len("<function_calls>"):])
			for {
				rest, ok = consumeTextFunction(rest, invokeFunction, invokeParameter, "</invoke>")
				if !ok {
					return false
				}
				if !strings.HasPrefix(rest, "<invoke") {
					break
				}
			}
			rest, ok = strings.CutPrefix(rest, "</function_calls>")
		default:
			return false
		}
		if !ok {
			return false
		}
		rest = strings.TrimSpace(rest)
	}
	return true
}

func consumeTextFunction(text string, function, parameter *regexp.Regexp, end string) (string, bool) {
	open := function.FindString(text)
	if open == "" {
		return "", false
	}
	text = strings.TrimSpace(text[len(open):])
	for strings.HasPrefix(text, "<parameter") {
		tag := parameter.FindString(text)
		if tag == "" {
			return "", false
		}
		_, tail, ok := strings.Cut(text[len(tag):], "</parameter>")
		if !ok {
			return "", false
		}
		text = strings.TrimSpace(tail)
	}
	tail, ok := strings.CutPrefix(text, end)
	return strings.TrimSpace(tail), ok
}
