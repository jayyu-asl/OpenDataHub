package bootstrap

import (
	"errors"
	"os"

	"golang.org/x/crypto/ssh"
)

const (
	ReasonKeyMissing     = "ssh_key_unreadable"
	ReasonKeyPermissions = "ssh_key_permissions"
	ReasonKeyEncrypted   = "ssh_key_encrypted"
	ReasonKeyInvalid     = "ssh_key_invalid"
)

type Refusal struct {
	Reason string
}

func (r *Refusal) Error() string {
	return "bootstrap: " + r.Reason
}

func LoadSigner(path string) (ssh.Signer, *Refusal) {
	if path == "" {
		return nil, &Refusal{Reason: ReasonKeyMissing}
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, &Refusal{Reason: ReasonKeyMissing}
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, &Refusal{Reason: ReasonKeyPermissions}
	}

	source, err := os.ReadFile(path)
	if err != nil {
		return nil, &Refusal{Reason: ReasonKeyMissing}
	}

	signer, err := ssh.ParsePrivateKey(source)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, &Refusal{Reason: ReasonKeyEncrypted}
		}
		return nil, &Refusal{Reason: ReasonKeyInvalid}
	}
	return signer, nil
}
