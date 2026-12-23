package mlai

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	defaultRunTitle    = "Laptop Task"
	maxRunTitleRunes   = 80
	runTitleWordLimit  = 5
	runTitleWordCutoff = 24
)

var (
	titleCodeFence     = regexp.MustCompile("(?s)```.*?(```|$)")
	titleURL           = regexp.MustCompile(`(?i)\b(https?://|www\.)\S+`)
	titleContraction   = regexp.MustCompile(`(?i)['’](s|t|re|ll|d|m|ve)\b`)
	titleSkipToken     = regexp.MustCompile(`(?i)[/\\]|^[~.@]|@|^\[(image|file|attachment)`)
	titleSecretAssign  = regexp.MustCompile(`(?i)^[\w.-]*(pass|pwd|token|secret|key|pin)\w*\s*[=:]\s*\S`)
	titleSecretKey     = regexp.MustCompile(`(?i)^(passwords?|passwd|pass|pwd|passcode|passphrase|pin|tokens?|secrets?|keys?|apikey|api_key|access_key|secret_key|credentials?)$`)
	titleSecretPrefix  = regexp.MustCompile(`^(?:(?:sk|pk|rk|whsec|ghp|gho|ghu|ghs|ghr|github_pat|glpat|xox[abposr]|hf|npm|pypi)[-_][\w.-]{6,}|(?:AKIA|ASIA)[A-Z0-9]{12,}|AIza[\w-]{20,}|ya29\.[\w.-]{10,}|eyJ[\w-]{10,})`)
	titleSecretFixed   = regexp.MustCompile(`^(?:AKIA|ASIA)[A-Z0-9]{12,}|^AIza[\w-]{20,}|^ya29\.[\w.-]{10,}|^eyJ[\w-]{10,}`)
	titleDottedName    = regexp.MustCompile(`(?i)^([\p{L}\p{M}\p{N}_-]+)\.[a-z][a-z0-9]{0,4}$`)
	titleNumericSymbol = regexp.MustCompile(`[\p{N}#]`)
	titleLetter        = regexp.MustCompile(`\p{L}`)
	titleMixedSymbol   = regexp.MustCompile(`[\p{N}_=:$!%*+-]`)
	titleLowerUpper    = regexp.MustCompile(`\p{Ll}\p{Lu}`)
	titleHyphenPair    = regexp.MustCompile(`^\p{L}{2,}-\p{L}{2,}$`)
	titleSingleASCII   = regexp.MustCompile(`(?i)^[a-z]$`)
	titleWordSplit     = regexp.MustCompile(`[^\p{L}\p{M}\p{N}]+`)
	titlePartSplit     = regexp.MustCompile(`[-_.]+`)
	titleFilesWord     = regexp.MustCompile(`(?i)^files?$`)
	titleNegatedStart  = regexp.MustCompile(`(?i)^\s*(?:please\s+)?(?:do\s+not|don['’]?t|never|no\s+need\s+to|without|avoid)\b`)
	titleNeverMind     = regexp.MustCompile(`(?i)^\s*(?:please\s+)?never\s+mind\b`)
	titleNegatedTail   = regexp.MustCompile(`(?i)(?:[,;]|\s(?:and|but))\s*(?:please\s+)?(?:do\s+not|don['’]?t|never|without|avoid)\b[^.?!\n]*`)
	titleQuestionStart = regexp.MustCompile(`(?i)^\s*(what|how|why|when|where|who|explain|tell)\b`)
	titleTrailingQuest = regexp.MustCompile(`\?\s*$`)
	titleWhitespace    = regexp.MustCompile(`\s+`)
	titleStopwords     = titleStopwordSet()
	titleSuffixRules   = []struct {
		suffix  string
		pattern *regexp.Regexp
	}{
		{"Fix", regexp.MustCompile(`(?i)\b(fix|fixe[sd]|fixing|bug|bugs|broken|error|errors|crash\w*|fail\w*|issue|debug\w*|repair)\b`)},
		{"Build", regexp.MustCompile(`(?i)\b(build|create|make|add|implement\w*|scaffold|generate|write|set ?up|new)\b`)},
		{"Review", regexp.MustCompile(`(?i)\b(review\w*|check|audit|inspect|look|analy[sz]e)\b`)},
	}
	titleAbbreviations = map[string]string{
		"api": "API", "apis": "APIs", "css": "CSS", "html": "HTML", "ui": "UI", "ux": "UX", "ci": "CI", "cd": "CD",
		"pr": "PR", "prs": "PRs", "sql": "SQL", "url": "URL", "json": "JSON", "ios": "iOS", "jwt": "JWT", "sdk": "SDK",
		"cli": "CLI", "aws": "AWS", "gcp": "GCP", "db": "DB", "ai": "AI", "ml": "ML", "seo": "SEO", "csv": "CSV",
		"pdf": "PDF", "http": "HTTP", "https": "HTTPS", "dns": "DNS", "ssh": "SSH", "oauth": "OAuth", "github": "GitHub",
		"macos": "macOS", "npm": "npm", "js": "JS", "ts": "TS",
	}
)

func titleStopwordSet() map[string]bool {
	raw := "a an the to for of in on at by with from into onto about as and or but if so then than this that these those it its is are was were be been am do does did done i me my mine we us our you your yours he she they them their please pls plz kindly can could would should will shall may might must just also really maybe like help want wanted need needs needed lets let hey hi hello thanks thank ok okay now here there what how why when where which who whom whose some any all every something anything thing things get got go going make sure try trying im ive id dont doesnt didnt isnt cant wont not no yes very quite bit little lot new set up out failing broken current existing simple small quick basic few better good nice el la los las lo de del un una unos unas por para que y o en con al es se su sus le les des du et au aux der die das und ein eine einen zu mit von ist il di che per"
	fields := strings.Fields(raw)
	stopwords := make(map[string]bool, len(fields))
	for _, word := range fields {
		stopwords[word] = true
	}
	return stopwords
}

func trimTitlePunctuation(value string) string {
	runes := []rune(value)
	core := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
	}
	start := 0
	for start < len(runes) && !core(runes[start]) {
		start++
	}
	end := len(runes)
	for end > start && !core(runes[end-1]) {
		end--
	}
	if start >= end {
		return ""
	}
	return string(runes[start:end])
}

func titleSecretLike(token string) bool {
	if matched := titleSecretPrefix.FindString(token); matched != "" {
		if titleSecretFixed.MatchString(matched) || titleNumericSymbol.MatchString(matched) {
			return true
		}
	}
	for _, part := range titlePartSplit.Split(token, -1) {
		if len([]rune(part)) >= 10 && titleLetter.MatchString(part) && titleNumericSymbol.MatchString(part) {
			return true
		}
	}
	return false
}

func titleMixedToken(token string) bool {
	return titleMixedSymbol.MatchString(token) || titleLowerUpper.MatchString(token)
}

func titleCleanText(task string) string {
	text := string(task)
	text = titleCodeFence.ReplaceAllString(text, " ")
	text = strings.ReplaceAll(text, "`", " ")
	text = titleURL.ReplaceAllString(text, " ")
	return titleContraction.ReplaceAllString(text, "")
}

func splitTitleSentences(text string) []string {
	out := make([]string, 0, 4)
	current := strings.Builder{}
	runes := []rune(text)
	for index := 0; index < len(runes); index++ {
		r := runes[index]
		if r == '\n' {
			if current.Len() > 0 {
				out = append(out, current.String())
				current.Reset()
			}
			continue
		}
		_, _ = current.WriteRune(r)
		if r != '.' && r != '?' && r != '!' && r != ';' {
			continue
		}
		if index+1 < len(runes) && unicode.IsSpace(runes[index+1]) {
			out = append(out, current.String())
			current.Reset()
		}
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	return out
}

func negatedTitleSentence(sentence string) bool {
	if !titleNegatedStart.MatchString(sentence) {
		return false
	}
	return !titleNeverMind.MatchString(sentence)
}

func stripNegatedSentences(task string) string {
	text := string(task)
	parts := splitTitleSentences(text)
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if negatedTitleSentence(part) {
			continue
		}
		kept = append(kept, part)
	}
	trimmed := strings.TrimSpace(titleNegatedTail.ReplaceAllString(strings.Join(kept, " "), " "))
	if trimmed == strings.TrimSpace(text) {
		return text
	}
	return trimmed
}

func titleKeywords(task string) []string {
	text := titleCleanText(task)
	spaced := strings.ContainsAny(strings.TrimSpace(text), " \t\n\r\f\v")
	words := []string{}
	expectSecret := false
	for _, token := range strings.Fields(text) {
		if token == "" || titleSkipToken.MatchString(token) {
			continue
		}
		trimmed := trimTitlePunctuation(token)
		if titleSecretAssign.MatchString(trimmed) || titleSecretLike(trimmed) || (expectSecret && titleMixedToken(trimmed)) {
			expectSecret = false
			continue
		}
		if titleSecretKey.MatchString(trimmed) {
			expectSecret = true
		} else if trimmed != "" && !titleStopwords[strings.ToLower(trimmed)] {
			expectSecret = false
		}
		cleaned := titleDottedName.ReplaceAllString(trimTitlePunctuation(token), "$1")
		if cleaned == "" {
			continue
		}
		parts := []string{cleaned}
		keepWhole := (titleNumericSymbol.MatchString(cleaned) && titleLetter.MatchString(cleaned)) || (spaced && titleHyphenPair.MatchString(cleaned))
		if !keepWhole {
			parts = titleWordSplit.Split(cleaned, -1)
		}
		for _, part := range parts {
			if part == "" || !titleLetter.MatchString(part) || titleSingleASCII.MatchString(part) {
				continue
			}
			if titleStopwords[strings.ToLower(part)] {
				continue
			}
			runes := []rune(part)
			if len(runes) > runTitleWordCutoff {
				runes = runes[:runTitleWordCutoff]
			}
			words = append(words, string(runes))
		}
	}
	return words
}

func titleCapitalize(word string) string {
	if mapped, ok := titleAbbreviations[strings.ToLower(word)]; ok {
		return mapped
	}
	runes := []rune(word)
	if len(runes) > 1 {
		rest := string(runes[1:])
		if strings.Contains(rest, "#") || strings.ContainsAny(rest, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return word
		}
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func RunTitle(task, fallback string) string {
	if strings.TrimSpace(fallback) == "" {
		fallback = defaultRunTitle
	}
	text := stripNegatedSentences(task)
	words := titleKeywords(text)
	withoutFiles := make([]string, 0, len(words))
	for _, word := range words {
		if !titleFilesWord.MatchString(word) {
			withoutFiles = append(withoutFiles, word)
		}
	}
	if len(withoutFiles) >= 2 {
		words = withoutFiles
	}
	if len(words) == 0 {
		return fallback
	}
	if len(words) > 1 {
		limit := len(words)
		if limit > runTitleWordLimit {
			limit = runTitleWordLimit
		}
		display := make([]string, 0, limit)
		for _, word := range words[:limit] {
			display = append(display, titleCapitalize(word))
		}
		return strings.Join(display, " ")
	}
	head := titleCapitalize(words[0])
	suffix := ""
	for _, rule := range titleSuffixRules {
		if rule.pattern.MatchString(text) {
			suffix = rule.suffix
			break
		}
	}
	if suffix == "" {
		switch {
		case titleTrailingQuest.MatchString(text), titleQuestionStart.MatchString(text):
			suffix = "Chat"
		default:
			suffix = "Task"
		}
	}
	if strings.EqualFold(suffix, head) {
		suffix = "Task"
	}
	return head + " " + suffix
}

func RunTitleFromTask(task string) string {
	title := strings.TrimSpace(titleWhitespace.ReplaceAllString(RunTitle(task, ""), " "))
	runes := []rune(title)
	if len(runes) > maxRunTitleRunes {
		title = strings.TrimSpace(string(runes[:maxRunTitleRunes]))
	}
	return title
}
