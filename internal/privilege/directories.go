package privilege

import (
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	DirectoryMode              = "0750"
	ConfigurationDirectoryMode = "0755"
	ConfigurationOwner         = "root"
	ConfigurationGroup         = "root"
)

type DirectoryPlacement struct {
	Mode  string
	Owner string
	Group string
}

func DirectoryPlacementOf(kind, account, group string) DirectoryPlacement {
	if kind == rolemanifest.DirectoryConfiguration {
		return DirectoryPlacement{Mode: ConfigurationDirectoryMode, Owner: ConfigurationOwner, Group: ConfigurationGroup}
	}
	return DirectoryPlacement{Mode: DirectoryMode, Owner: account, Group: group}
}

func DirectoryEntry(placement DirectoryPlacement, path string) entry.Entry {
	return entry.Entry{
		Command: entry.InstallPath,
		Arguments: []string{
			"-d", "-m", placement.Mode, "-o", placement.Owner, "-g", placement.Group, path,
		},
	}
}

func HomePlacement(account, group string) DirectoryPlacement {
	return DirectoryPlacement{Mode: DirectoryMode, Owner: account, Group: group}
}

func HomeEntry(account, group, home string) entry.Entry {
	return DirectoryEntry(HomePlacement(account, group), home)
}

func DirectoryState(placement DirectoryPlacement) string {
	return placement.Owner + ":" + placement.Group + ":" + trimLeadingZeroes(placement.Mode)
}

func trimLeadingZeroes(mode string) string {
	for len(mode) > 1 && mode[0] == '0' {
		mode = mode[1:]
	}
	return mode
}
