package observation

const digestLength = 64

type Observation struct {
	Operation       string
	Probe           string
	ObservedState   string
	Satisfies       bool
	EvidenceDigest  string
	ActuatorState   string
	CommandDigest   string
	ExitStatus      int32
	Stdout          []byte
	Stderr          []byte
	StdoutTruncated bool
	StderrTruncated bool
}

func DigestValid(value string) bool {
	if len(value) != digestLength {
		return false
	}
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		default:
			return false
		}
	}
	return true
}
