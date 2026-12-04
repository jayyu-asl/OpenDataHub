package privilege

import "strings"

const (
	RuleUnparsableListing = "unparsable_listing"

	runAsRoot = "root"
	runAsAll  = "ALL"
	tagNoPass = "NOPASSWD"
	tagPass   = "PASSWD"
	emptyArgs = `""`
)

type EffectiveEntry struct {
	RunAs string
	Tag   string
	Text  string
}

type Effective struct {
	Entries []EffectiveEntry
}

type Missing struct {
	Account string
	Entry   string
}

type Comparison struct {
	Account  string
	Required []string
	Missing  []Missing
}

func (c Comparison) Covers() bool {
	return len(c.Missing) == 0
}

func (c Comparison) Lines() []string {
	lines := make([]string, 0, len(c.Missing))
	for _, missing := range c.Missing {
		lines = append(lines, missing.Entry)
	}
	return lines
}

func ParseListing(output string) (Effective, error) {
	effective := Effective{Entries: []EffectiveEntry{}}
	last := -1

	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "(") {
			entries, err := parsePrivilegeLine(trimmed)
			if err != nil {
				return Effective{}, err
			}
			effective.Entries = append(effective.Entries, entries...)
			last = len(effective.Entries) - 1
			continue
		}
		if last >= 0 && line != trimmed {
			effective.Entries[last].Text = effective.Entries[last].Text + " " + trimmed
			continue
		}
		last = -1
	}
	return effective, nil
}

func parsePrivilegeLine(line string) ([]EffectiveEntry, error) {
	runAs, remainder, found := strings.Cut(strings.TrimPrefix(line, "("), ")")
	if !found {
		return nil, refuse(RuleUnparsableListing, "the privilege line %q carries no run-as specification", line)
	}

	remainder = strings.TrimSpace(remainder)
	tag := ""
	for {
		token, rest, separated := strings.Cut(remainder, " ")
		if !separated || !isTag(token) {
			break
		}
		if tag == "" || token == tagPass {
			tag = strings.TrimSuffix(token, ":")
		}
		remainder = strings.TrimSpace(rest)
	}

	entries := make([]EffectiveEntry, 0, 2)
	for _, spec := range splitSpecs(remainder) {
		if spec == "" {
			continue
		}
		entries = append(entries, EffectiveEntry{RunAs: strings.TrimSpace(runAs), Tag: tag, Text: spec})
	}
	return entries, nil
}

func isTag(token string) bool {
	if !strings.HasSuffix(token, ":") || len(token) < 2 {
		return false
	}
	for _, char := range strings.TrimSuffix(token, ":") {
		upper := char >= 'A' && char <= 'Z'
		if !upper && char != '_' {
			return false
		}
	}
	return true
}

func (e Effective) Admits(command string) bool {
	for _, item := range e.Entries {
		if item.Admits(command) {
			return true
		}
	}
	return false
}

func (item EffectiveEntry) Admits(command string) bool {
	if item.Tag != tagNoPass {
		return false
	}
	if !item.runsAsRoot() {
		return false
	}
	return admitsSpec(item.Text, command)
}

func (item EffectiveEntry) runsAsRoot() bool {
	users, _, _ := strings.Cut(item.RunAs, ":")
	for _, candidate := range strings.Split(users, ",") {
		switch strings.TrimSpace(candidate) {
		case runAsRoot, runAsAll:
			return true
		}
	}
	return false
}

func (l List) Admits(command string) bool {
	for _, item := range l.Entries {
		if admitsSpec(item.Text(), command) {
			return true
		}
	}
	return false
}

func (e Emitted) List(principal string) (List, bool) {
	for _, list := range e.Lists {
		if list.Principal == principal {
			return list, true
		}
	}
	return List{}, false
}

func Compare(account string, required []string, effective Effective) Comparison {
	comparison := Comparison{
		Account:  account,
		Required: append(make([]string, 0, len(required)), required...),
		Missing:  []Missing{},
	}
	for _, command := range required {
		if effective.Admits(command) {
			continue
		}
		comparison.Missing = append(comparison.Missing, Missing{Account: account, Entry: command})
	}
	return comparison
}

func splitSpecs(pattern string) []string {
	specs := make([]string, 0, 2)
	for _, spec := range strings.Split(pattern, ", ") {
		specs = append(specs, strings.TrimSpace(spec))
	}
	return specs
}

func admitsSpec(pattern, command string) bool {
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return false
	}
	patternCommand, patternArguments, patternHasArguments := strings.Cut(pattern, " ")
	commandPath, commandArguments, commandHasArguments := strings.Cut(command, " ")
	if !Matches(patternCommand, commandPath, true) {
		return false
	}
	switch {
	case !patternHasArguments:
		return true
	case strings.TrimSpace(patternArguments) == emptyArgs:
		return !commandHasArguments
	case !commandHasArguments:
		return false
	}
	return Matches(strings.TrimSpace(patternArguments), commandArguments, false)
}

func Matches(pattern, text string, pathAware bool) bool {
	patternIndex, textIndex := 0, 0
	starPattern, starText := -1, 0

	for textIndex < len(text) {
		if patternIndex < len(pattern) {
			switch pattern[patternIndex] {
			case '?':
				if !(pathAware && text[textIndex] == '/') {
					patternIndex++
					textIndex++
					continue
				}
			case '*':
				starPattern, starText = patternIndex, textIndex
				patternIndex++
				continue
			case '[':
				if end, ok := classEnd(pattern, patternIndex); ok {
					if inClass(pattern[patternIndex:end], text[textIndex]) && !(pathAware && text[textIndex] == '/') {
						patternIndex = end
						textIndex++
						continue
					}
				} else if pattern[patternIndex] == text[textIndex] {
					patternIndex++
					textIndex++
					continue
				}
			case '\\':
				if patternIndex+1 < len(pattern) && pattern[patternIndex+1] == text[textIndex] {
					patternIndex += 2
					textIndex++
					continue
				}
			default:
				if pattern[patternIndex] == text[textIndex] {
					patternIndex++
					textIndex++
					continue
				}
			}
		}
		if starPattern < 0 {
			return false
		}
		if pathAware && text[starText] == '/' {
			return false
		}
		starText++
		textIndex = starText
		patternIndex = starPattern + 1
	}
	for patternIndex < len(pattern) && pattern[patternIndex] == '*' {
		patternIndex++
	}
	return patternIndex == len(pattern)
}

func classEnd(pattern string, start int) (int, bool) {
	index := start + 1
	if index < len(pattern) && (pattern[index] == '!' || pattern[index] == '^') {
		index++
	}
	if index < len(pattern) && pattern[index] == ']' {
		index++
	}
	for index < len(pattern) && pattern[index] != ']' {
		index++
	}
	if index >= len(pattern) {
		return 0, false
	}
	return index + 1, true
}

func inClass(class string, candidate byte) bool {
	body := class[1 : len(class)-1]
	negated := false
	if body != "" && (body[0] == '!' || body[0] == '^') {
		negated = true
		body = body[1:]
	}

	found := false
	for index := 0; index < len(body); index++ {
		if index+2 < len(body) && body[index+1] == '-' {
			if body[index] <= candidate && candidate <= body[index+2] {
				found = true
			}
			index += 2
			continue
		}
		if body[index] == candidate {
			found = true
		}
	}
	return found != negated
}
