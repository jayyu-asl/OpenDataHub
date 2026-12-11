package privilege

import (
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	StagingDirectoryMode = "0700"
)

type Placement struct {
	Family       string
	Role         string
	Staged       string
	Directory    string
	Destination  string
	Mode         string
	Owner        string
	Group        string
	Account      string
	AccountGroup string
}

func PlacementOf(manifest rolemanifest.Manifest, family, role string, file rolemanifest.ConfigurationFile) Placement {
	account := manifest.Accounts[rolemanifest.Agent]
	return Placement{
		Family:       family,
		Role:         role,
		Staged:       manifest.ConfigurationStagingPath(family, role, file.Path),
		Directory:    manifest.ConfigurationStagedDirectory(family, role, file.Path),
		Destination:  file.Path,
		Mode:         file.Mode,
		Owner:        file.Owner,
		Group:        file.Group,
		Account:      account.Name,
		AccountGroup: account.Group,
	}
}

func DeclaredPlacements(manifest rolemanifest.Manifest) []Placement {
	placements := []Placement{}
	for _, family := range manifest.Families {
		for _, role := range family.Roles {
			for _, file := range role.ConfigurationFiles {
				placements = append(placements, PlacementOf(manifest, family.Family, role.Role, file))
			}
		}
	}
	return placements
}

func (p Placement) DirectoryEntry() entry.Entry {
	return entry.Entry{
		Command:   entry.InstallPath,
		Arguments: []string{"-d", "-m", StagingDirectoryMode, "-o", p.Account, "-g", p.AccountGroup, p.Directory},
	}
}

func (p Placement) StagingEntry() entry.Entry {
	return entry.Entry{
		Command:   entry.TeePath,
		Arguments: []string{p.Staged},
	}
}

func (p Placement) InstallEntry() entry.Entry {
	return entry.Entry{
		Command:   entry.InstallPath,
		Arguments: []string{"-m", p.Mode, "-o", p.Owner, "-g", p.Group, p.Staged, p.Destination},
	}
}

func (p Placement) Commands() []entry.Entry {
	return []entry.Entry{p.DirectoryEntry(), p.StagingEntry(), p.InstallEntry()}
}
