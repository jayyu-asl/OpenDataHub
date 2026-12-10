package entry

import "strings"

const (
	SudoPath       = "/usr/bin/sudo"
	NonInteractive = "-n"
	SystemctlPath  = "/usr/bin/systemctl"
	InstallPath    = "/usr/bin/install"
	TeePath        = "/usr/bin/tee"
	GroupaddPath   = "/usr/sbin/groupadd"
	UseraddPath    = "/usr/sbin/useradd"
	DnfPath        = "/usr/bin/dnf"
	NologinShell   = "/sbin/nologin"
)

const (
	listFlag       = "-l"
	listTerminator = "--"
	runAsFlag      = "-u"
	rootRunAs      = "root"
)

type Entry struct {
	Command   string
	Arguments []string
	RunAs     string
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
	argv := make([]string, 0, len(e.Arguments)+5)
	argv = append(argv, SudoPath, NonInteractive)
	if e.RunAs != "" {
		argv = append(argv, runAsFlag, e.RunAs)
	}
	return append(argv, e.Argv()...)
}

func (e Entry) RunAsTarget() string {
	if e.RunAs == "" {
		return rootRunAs
	}
	return e.RunAs
}

func (e Entry) PermitProbeArgv() []string {
	argv := make([]string, 0, len(e.Arguments)+5)
	argv = append(argv, SudoPath, NonInteractive, listFlag, listTerminator)
	return append(argv, e.Argv()...)
}

func (e Entry) Text() string {
	return strings.Join(e.Argv(), " ")
}

var sudoEscapes = strings.NewReplacer("\\", "\\\\", ",", "\\,", ":", "\\:", "#", "\\#", "!", "\\!")

func (e Entry) SudoText() string {
	return sudoEscapes.Replace(e.Text())
}

func ListArgv() []string {
	return []string{SudoPath, NonInteractive, listFlag}
}
