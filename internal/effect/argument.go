package effect

import "strings"

const ForbiddenCharacters = ";|&$`<>()\\'\" \t\n\r"

var forbiddenTokens = map[string]bool{
	"ALL":      true,
	"all":      true,
	"sh":       true,
	"bash":     true,
	"zsh":      true,
	"ksh":      true,
	"dash":     true,
	"csh":      true,
	"fish":     true,
	"env":      true,
	"python":   true,
	"python3":  true,
	"perl":     true,
	"ruby":     true,
	"node":     true,
	"awk":      true,
	"find":     true,
	"-exec":    true,
	"-c":       true,
	"sudo":     true,
	"su":       true,
	"kinit":    true,
	"keytab":   true,
	"visudo":   true,
	"sudoedit": true,
}

var forbiddenFragments = []string{"keytab"}

func ForbiddenToken(token string) bool {
	return forbiddenTokens[token]
}

func ForbiddenArgument(argument string) bool {
	for _, fragment := range forbiddenFragments {
		if strings.Contains(argument, fragment) {
			return true
		}
	}
	return false
}

func LiteralArgument(token string) bool {
	if token == "" || ForbiddenToken(token) || ForbiddenArgument(token) {
		return false
	}
	if strings.ContainsAny(token, ForbiddenCharacters) || strings.Contains(token, "..") {
		return false
	}
	if strings.HasPrefix(token, "-") {
		return Literal(strings.TrimLeft(token, "-"))
	}
	if Literal(token) {
		return true
	}
	if literalAddress(token) {
		return true
	}
	if !LiteralAbsolutePath(token) {
		return false
	}
	return !ForbiddenToken(token[strings.LastIndex(token, "/")+1:])
}

func LiteralPathArgument(path string) bool {
	if !LiteralAbsolutePath(path) || ForbiddenArgument(path) {
		return false
	}
	return !ForbiddenToken(path[strings.LastIndex(path, "/")+1:])
}

func literalAddress(token string) bool {
	host, port, found := strings.Cut(token, ":")
	if !found || port == "" {
		return false
	}
	for _, segment := range []string{host, port} {
		if !Literal(segment) {
			return false
		}
	}
	return true
}
