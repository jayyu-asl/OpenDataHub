package effect

import "strings"

func LiteralAbsolutePath(path string) bool {
	if !strings.HasPrefix(path, "/") || path == "/" {
		return false
	}
	if strings.Contains(path, "..") {
		return false
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if !Literal(segment) {
			return false
		}
	}
	return true
}
