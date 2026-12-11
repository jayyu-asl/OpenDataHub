package sudoers

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var ErrUnreadable = errors.New("sudoers: the listing cannot be read")

var tags = map[string]bool{
	"EXEC":         true,
	"NOEXEC":       true,
	"FOLLOW":       true,
	"NOFOLLOW":     true,
	"LOG_INPUT":    true,
	"NOLOG_INPUT":  true,
	"LOG_OUTPUT":   true,
	"NOLOG_OUTPUT": true,
	"MAIL":         true,
	"NOMAIL":       true,
	"INTERCEPT":    true,
	"NOINTERCEPT":  true,
	"PASSWD":       true,
	"NOPASSWD":     true,
	"SETENV":       true,
	"NOSETENV":     true,
}

var printedEscapes = map[byte]bool{'=': true, ',': true, ':': true, '#': true, '!': true}

var sudoOrigins = []string{"sudo:", "sorry, user "}

var sudoDenials = []string{
	"a password is required",
	"is not in the sudoers file",
	"is not allowed to run sudo on",
	"may not run sudo on",
	"is not allowed to execute",
	"no tty present",
}

func Refused(stderr string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		message := strings.ToLower(strings.TrimSpace(line))
		if !sudoOriginated(message) {
			continue
		}
		for _, denial := range sudoDenials {
			if strings.Contains(message, denial) {
				return true
			}
		}
	}
	return false
}

func sudoOriginated(message string) bool {
	for _, origin := range sudoOrigins {
		if strings.HasPrefix(message, origin) {
			return true
		}
	}
	return false
}

type Grant struct {
	Runas   string
	Tags    []string
	Command string
}

type Listing struct {
	Grants []Grant
}

func Match(pattern, text string) bool {
	patternIndex, textIndex := 0, 0
	starIndex, matchIndex := -1, 0
	for textIndex < len(text) {
		switch {
		case patternIndex < len(pattern) && (pattern[patternIndex] == '?' || pattern[patternIndex] == text[textIndex]):
			patternIndex++
			textIndex++
		case patternIndex < len(pattern) && pattern[patternIndex] == '*':
			starIndex = patternIndex
			matchIndex = textIndex
			patternIndex++
		case starIndex >= 0:
			patternIndex = starIndex + 1
			matchIndex++
			textIndex = matchIndex
		default:
			return false
		}
	}
	for patternIndex < len(pattern) && pattern[patternIndex] == '*' {
		patternIndex++
	}
	return patternIndex == len(pattern)
}

func ParseListing(output string) (Listing, error) {
	listing := Listing{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || !strings.HasPrefix(line, "(") {
			continue
		}
		grants, err := parsePrivilegeLine(line)
		if err != nil {
			return Listing{}, err
		}
		listing.Grants = append(listing.Grants, grants...)
	}
	return listing, nil
}

func (l Listing) Commands() []string {
	commands := make([]string, 0, len(l.Grants))
	for _, grant := range l.Grants {
		commands = append(commands, grant.Command)
	}
	return commands
}

func (l Listing) Admitted() []string {
	admitted := make([]string, 0, len(l.Grants))
	for _, grant := range l.Grants {
		if grant.admitted() {
			admitted = append(admitted, grant.Command)
		}
	}
	return admitted
}

func (l Listing) Admits(required string) bool {
	return Admits(l.Admitted(), required)
}

func Admits(granted []string, required string) bool {
	for _, command := range granted {
		if !literalExecutable(command) {
			continue
		}
		if Match(command, required) {
			return true
		}
	}
	return false
}

func (g Grant) admitted() bool {
	return literalRunAs(g.Runas) && passwordless(g.Tags) && literalExecutable(g.Command)
}

func literalExecutable(command string) bool {
	executable, _, _ := strings.Cut(command, " ")
	return !strings.ContainsAny(executable, "*?[")
}

func literalRunAs(runas string) bool {
	users, _, _ := strings.Cut(runas, ":")
	if strings.Contains(users, ",") {
		return false
	}
	user := strings.TrimSpace(users)
	if user == "#0" {
		return true
	}
	for index, char := range user {
		lower := char >= 'a' && char <= 'z'
		upper := char >= 'A' && char <= 'Z'
		digit := char >= '0' && char <= '9'
		if lower || upper || digit {
			continue
		}
		if index > 0 && (char == '_' || char == '-') {
			continue
		}
		return false
	}
	return true
}

func passwordless(applied []string) bool {
	passwordFree, passwordRequired := false, false
	for _, tag := range applied {
		switch tag {
		case "NOPASSWD":
			passwordFree = true
		case "PASSWD":
			passwordRequired = true
		}
	}
	return passwordFree && !passwordRequired
}

func parsePrivilegeLine(line string) ([]Grant, error) {
	closing := strings.Index(line, ")")
	if closing < 0 {
		return nil, fmt.Errorf("%w: %q carries no run-as specification", ErrUnreadable, line)
	}
	runas := strings.TrimSpace(line[1:closing])
	if runas == "" {
		return nil, fmt.Errorf("%w: %q carries an empty run-as specification", ErrUnreadable, line)
	}
	rest := strings.TrimSpace(line[closing+1:])
	if rest == "" {
		return nil, fmt.Errorf("%w: %q carries no command", ErrUnreadable, line)
	}

	segments, err := splitCommands(rest)
	if err != nil {
		return nil, err
	}

	applied := map[string]bool{}
	grants := make([]Grant, 0, len(segments))
	for _, segment := range segments {
		command, own, err := parseTags(segment)
		if err != nil {
			return nil, err
		}
		for _, tag := range own {
			applied[tag] = true
			switch tag {
			case "NOPASSWD":
				delete(applied, "PASSWD")
			case "PASSWD":
				delete(applied, "NOPASSWD")
			}
		}
		grants = append(grants, Grant{Runas: runas, Tags: sortedTags(applied), Command: unescape(command)})
	}
	return grants, nil
}

func unescape(command string) string {
	restored := strings.Builder{}
	for index := 0; index < len(command); index++ {
		if command[index] == '\\' && index+1 < len(command) && printedEscapes[command[index+1]] {
			restored.WriteByte(command[index+1])
			index++
			continue
		}
		restored.WriteByte(command[index])
	}
	return restored.String()
}

func splitCommands(rest string) ([]string, error) {
	segments := make([]string, 0, 2)
	start := 0
	for index := 0; index < len(rest); index++ {
		if rest[index] != ',' || (index > 0 && rest[index-1] == '\\') {
			continue
		}
		if index+1 >= len(rest) || rest[index+1] != ' ' {
			return nil, fmt.Errorf("%w: %q separates commands without a space", ErrUnreadable, rest)
		}
		segment := strings.TrimSpace(rest[start:index])
		if segment == "" {
			return nil, fmt.Errorf("%w: %q carries an empty command", ErrUnreadable, rest)
		}
		segments = append(segments, segment)
		start = index + 1
	}
	last := strings.TrimSpace(rest[start:])
	if last == "" {
		return nil, fmt.Errorf("%w: %q carries an empty command", ErrUnreadable, rest)
	}
	return append(segments, last), nil
}

func parseTags(segment string) (string, []string, error) {
	rest := segment
	own := make([]string, 0, 2)
	for {
		name, after, found := strings.Cut(rest, ":")
		if !found {
			break
		}
		candidate := strings.TrimSpace(name)
		if !tags[candidate] {
			break
		}
		own = append(own, candidate)
		rest = strings.TrimSpace(after)
	}
	if rest == "" {
		return "", nil, fmt.Errorf("%w: %q carries a tag and no command", ErrUnreadable, segment)
	}
	if strings.HasPrefix(rest, "!") {
		return "", nil, fmt.Errorf("%w: %q negates a command", ErrUnreadable, segment)
	}
	return rest, own, nil
}

func sortedTags(applied map[string]bool) []string {
	ordered := make([]string, 0, len(applied))
	for tag := range applied {
		ordered = append(ordered, tag)
	}
	sort.Strings(ordered)
	return ordered
}
