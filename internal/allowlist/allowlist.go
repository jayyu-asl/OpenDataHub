package allowlist

import "strings"

const (
	runUserPath      = "/usr/sbin/runuser"
	runUserAccount   = "-u"
	runUserSeparator = "--"
	zooKeeperClient  = "/zkCli.sh"
	queryArgument    = "--query"
	showVerb         = "show"
)

var readOnlyZooKeeperVerbs = []string{"listquota", "srvr", "ruok", "conf", "get", "ls"}

var findActions = []string{"-exec", "-execdir", "-delete", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"}

func ReadOnly(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	if argv[0] == runUserPath {
		for index, argument := range argv {
			if argument != runUserSeparator || index+2 > len(argv) {
				continue
			}
			if index < 2 || argv[1] != runUserAccount {
				return false
			}
			return ReadOnly(argv[index+1:])
		}
		return false
	}
	switch baseOf(argv[0]) {
	case "cat", "getent", "nc":
		return true
	case "rpm":
		return len(argv) == 3 && argv[1] == queryArgument
	case "find":
		return readsOnly(argv[1:])
	case "systemctl":
		return len(argv) >= 3 && argv[1] == showVerb
	case "sha256sum":
		return len(argv) >= 2
	case "stat":
		return len(argv) >= 2 && argv[1] == "-c"
	case "test":
		return len(argv) == 3 && argv[1] == "-x"
	}
	if !strings.HasSuffix(argv[0], zooKeeperClient) {
		return false
	}
	for _, argument := range argv[1:] {
		for _, verb := range readOnlyZooKeeperVerbs {
			if argument == verb {
				return true
			}
		}
	}
	return false
}

func readsOnly(arguments []string) bool {
	for _, argument := range arguments {
		for _, action := range findActions {
			if argument == action {
				return false
			}
		}
	}
	return true
}

func baseOf(command string) string {
	if index := strings.LastIndex(command, "/"); index >= 0 {
		return command[index+1:]
	}
	return command
}
