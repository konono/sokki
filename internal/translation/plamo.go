package translation

import "strings"

// PLaMo Translate (Preferred Networks) uses its own prompt format and takes no
// system prompt, so it goes to /completions with the prompt built here.
// sokki never downloads or bundles PLaMo: the user serves it on their own
// OpenAI-compatible server (translation.base_url) under the PLaMo Community
// License.
//
// The prompt starts with an explicit BOS token because oMLX's /completions
// does not add one. Earlier lines go in the context section, which the model
// uses for reference without translating it.
const (
	plamoBOS = "<|plamo:bos|>"
	plamoTag = "<|plamo:tag|>"
)

// plamoStop ends generation at the next section or document.
var plamoStop = []string{plamoTag, plamoBOS}

// plamoFence keeps transcript text from opening a PLaMo control token.
var plamoFence = strings.NewReplacer("<|plamo:", "<|plamo :")

func plamoPrompt(contextLines, target []string) string {
	var b strings.Builder
	b.WriteString(plamoBOS + plamoTag + "dataset<|plamo:msg|>translation")
	if len(contextLines) > 0 {
		b.WriteString(plamoTag + "context<|plamo:msg|>")
		b.WriteString(plamoFence.Replace(strings.Join(contextLines, "\n")))
	}
	b.WriteString(plamoTag + "input<|plamo:key|>lang<|plamo:val|>en<|plamo:msg|>")
	b.WriteString(plamoFence.Replace(strings.Join(target, "\n")))
	b.WriteString(plamoTag + "output<|plamo:key|>lang<|plamo:val|>ja<|plamo:msg|>")
	return b.String()
}

// holdPLaMoStop removes a trailing piece that may be the start of a stop
// token still arriving in the next chunk ("訳<|plamo:" before "tag|>"), so a
// partial display never shows a control-token fragment.
func holdPLaMoStop(s string) string {
	for _, stop := range plamoStop {
		for k := min(len(stop)-1, len(s)); k > 0; k-- {
			if strings.HasSuffix(s, stop[:k]) {
				s = s[:len(s)-k]
				break
			}
		}
	}
	return s
}

// cleanPLaMo drops a control token that a server streamed before applying the
// stop sequences, and surrounding whitespace.
func cleanPLaMo(s string) string {
	for _, stop := range plamoStop {
		if i := strings.Index(s, stop); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}
