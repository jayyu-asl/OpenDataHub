package privilege

import (
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
)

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

func (l List) Admits(command string) bool {
	return sudoers.Admits(entryTexts(l), command)
}

func (e Emitted) List(principal string) (List, bool) {
	for _, list := range e.Lists {
		if list.Principal == principal {
			return list, true
		}
	}
	return List{}, false
}

func Compare(account string, required []string, listing sudoers.Listing) Comparison {
	granted := listing.Admitted()
	comparison := Comparison{
		Account:  account,
		Required: append(make([]string, 0, len(required)), required...),
		Missing:  []Missing{},
	}
	for _, command := range required {
		if sudoers.Admits(granted, command) {
			continue
		}
		comparison.Missing = append(comparison.Missing, Missing{Account: account, Entry: command})
	}
	return comparison
}

func entryTexts(list List) []string {
	texts := make([]string, 0, len(list.Entries))
	for _, item := range list.Entries {
		texts = append(texts, item.Text())
	}
	return texts
}
