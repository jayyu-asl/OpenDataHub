package sshroute

type Permit int

const (
	PermitUnknown Permit = iota
	PermitGranted
	PermitDenied
)

func PermitOf(result Result, err error) Permit {
	if err != nil {
		return PermitUnknown
	}
	switch result.ExitCode {
	case 0:
		return PermitGranted
	case 1:
		return PermitDenied
	}
	return PermitUnknown
}
