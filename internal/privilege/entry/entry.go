package entry

import "strings"

const (
	SudoPath       = "/usr/bin/sudo"
	NonInteractive = "-n"
	SystemctlPath  = "/usr/bin/systemctl"
	InstallPath    = "/usr/bin/install"
	GroupaddPath   = "/usr/sbin/groupadd"
	UseraddPath    = "/usr/sbin/useradd"
	Sha256sumPath  = "/usr/bin/sha256sum"
	DnfPath        = "/usr/bin/dnf"
	NologinShell   = "/sbin/nologin"
)

const (
	listFlag       = "-l"
	listTerminator = "--"
)

type Entry struct {
	Command   string
	Arguments []string
	Note      string
}

func Systemctl(verb, unit string) Entry {
	arguments := []string{verb}
	if unit != "" {
		arguments = append(arguments, unit)
	}
	return Entry{Command: SystemctlPath, Arguments: arguments}
}

func (e Entry) Argv() []string {
	argv := make([]string, 0, len(e.Arguments)+1)
	argv = append(argv, e.Command)
	return append(argv, e.Arguments...)
}

func (e Entry) SudoArgv() []string {
	argv := make([]string, 0, len(e.Arguments)+3)
	argv = append(argv, SudoPath, NonInteractive)
	return append(argv, e.Argv()...)
}

func (e Entry) PermitProbeArgv() []string {
	argv := make([]string, 0, len(e.Arguments)+5)
	argv = append(argv, SudoPath, NonInteractive, listFlag, listTerminator)
	return append(argv, e.Argv()...)
}

func (e Entry) Text() string {
	return strings.Join(e.Argv(), " ")
}

func ListArgv() []string {
	return []string{SudoPath, NonInteractive, listFlag}
}
