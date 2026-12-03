package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"filippo.io/age"
)

const (
	SchemaVersion         = 1
	EnvRecoveryPassphrase = "ODH_RECOVERY_PASSPHRASE"

	MaxOperationsAge = 24 * time.Hour

	fileMode         = 0o600
	temporaryPattern = ".odh-recovery-"
)

var (
	ErrPassphraseMissing = errors.New("recovery package: the recovery passphrase is not set")
	ErrPassphrase        = errors.New("recovery package: the passphrase does not open the package")
	ErrNotFound          = errors.New("recovery package: no Recovery Package at the given path")
	ErrCorrupt           = errors.New("recovery package: the package is not readable")
	ErrSchemaVersion     = errors.New("recovery package: unsupported schema version")
	ErrLedger            = errors.New("recovery package: the schema ledger records no applied version")

	ErrController      = errors.New("recovery package: the controller chain is not usable")
	ErrControllerStale = errors.New("recovery package: the controller chain is older than the keystore")
	ErrControllerMatch = errors.New("recovery package: the controller chain does not match the keystore")
	ErrTrustAnchor     = errors.New("recovery package: the trust anchors are not usable")

	ErrKeystoreSealed = errors.New("recovery package: the sealed keystore does not open with the keystore passphrase")
	ErrKeystoreMatch  = errors.New("recovery package: the sealed keystore does not match the package controller")
	ErrKeystorePath   = errors.New("recovery package: no keystore path is known")

	ErrDatabaseEngine   = errors.New("recovery package: the database engine is not admitted")
	ErrDatabaseVersions = errors.New("recovery package: the schema versions do not match the embedded migration set")
	ErrDatabaseChecksum = errors.New("recovery package: the schema checksum does not match the embedded migration")
	ErrBackupMissing    = errors.New("recovery package: the backup file is missing")
	ErrBackupUnknown    = errors.New("recovery package: the package records no backup")
	ErrBackupMismatch   = errors.New("recovery package: the backup file does not match the package")

	ErrOperations      = errors.New("recovery package: the package carries no operations export")
	ErrOperationsStale = errors.New("recovery package: the operations export is stale")
)

type Package struct {
	SchemaVersion int        `json:"schema_version"`
	CreatedAt     time.Time  `json:"created_at"`
	Controller    Controller `json:"controller"`
	TrustAnchors  []string   `json:"trust_anchors"`
	Keystore      Keystore   `json:"keystore"`
	Database      Database   `json:"database"`
	Operations    Operations `json:"operations"`
}

type Controller struct {
	DNSName     string   `json:"dns_name"`
	Fingerprint string   `json:"fingerprint"`
	ChainPEM    []string `json:"chain_pem"`
}

type Keystore struct {
	Path   string `json:"path"`
	Sealed []byte `json:"sealed"`
}

type Database struct {
	Engine   string    `json:"engine"`
	Versions []Version `json:"versions"`
	Backup   *Backup   `json:"backup"`
}

type Version struct {
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
}

type Backup struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type Operations struct {
	GeneratedAt    time.Time          `json:"generated_at"`
	Unresolved     []UnresolvedIntent `json:"unresolved"`
	StaleOwnership []StaleOwnership   `json:"stale_ownership"`
}

type UnresolvedIntent struct {
	OperationID    string     `json:"operation_id"`
	IntentID       string     `json:"intent_id"`
	TargetRef      string     `json:"target_ref"`
	State          string     `json:"state"`
	Holder         *string    `json:"holder"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at"`
}

type StaleOwnership struct {
	IntentID       string    `json:"intent_id"`
	Holder         string    `json:"holder"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

func Encode(pkg Package) ([]byte, error) {
	if pkg.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: %d", ErrSchemaVersion, pkg.SchemaVersion)
	}
	return json.Marshal(pkg)
}

func Seal(path, passphrase string, pkg Package) error {
	plaintext, err := Encode(pkg)
	if err != nil {
		return err
	}
	sealed, err := Encrypt(plaintext, passphrase)
	if err != nil {
		return err
	}
	return writeAtomically(path, sealed)
}

func Open(path, passphrase string) (Package, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Package{}, fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		return Package{}, fmt.Errorf("%w: %s", ErrCorrupt, path)
	}
	return Decode(source, passphrase)
}

func Decode(source []byte, passphrase string) (Package, error) {
	plaintext, err := Decrypt(source, passphrase)
	if err != nil {
		return Package{}, err
	}

	var pkg Package
	if err := json.Unmarshal(plaintext, &pkg); err != nil {
		return Package{}, fmt.Errorf("%w: the payload is not a recovery package", ErrCorrupt)
	}
	if pkg.SchemaVersion != SchemaVersion {
		return Package{}, fmt.Errorf("%w: %d", ErrSchemaVersion, pkg.SchemaVersion)
	}
	return pkg, nil
}

func Encrypt(plaintext []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrPassphraseMissing
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, fmt.Errorf("%w: the encryption cannot be prepared", ErrCorrupt)
	}

	var sealed bytes.Buffer
	writer, err := age.Encrypt(&sealed, recipient)
	if err != nil {
		return nil, fmt.Errorf("%w: the payload cannot be encrypted", ErrCorrupt)
	}
	if _, err := writer.Write(plaintext); err != nil {
		return nil, fmt.Errorf("%w: the payload cannot be encrypted", ErrCorrupt)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("%w: the payload cannot be encrypted", ErrCorrupt)
	}
	return sealed.Bytes(), nil
}

func Decrypt(source []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrPassphraseMissing
	}
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, fmt.Errorf("%w: the payload carries no passphrase stanza", ErrCorrupt)
	}

	plaintext, err := age.Decrypt(bytes.NewReader(source), identity)
	if err != nil {
		if errors.Is(err, age.ErrIncorrectIdentity) {
			return nil, ErrPassphrase
		}
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	payload, err := io.ReadAll(plaintext)
	if err != nil {
		return nil, fmt.Errorf("%w: the payload cannot be read", ErrCorrupt)
	}
	return payload, nil
}

func writeAtomically(path string, payload []byte) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, temporaryPattern)
	if err != nil {
		return fmt.Errorf("recovery package: no temporary file in %s", directory)
	}
	name := temporary.Name()
	discard := func() {
		_ = temporary.Close()
		_ = os.Remove(name)
	}

	if err := temporary.Chmod(fileMode); err != nil {
		discard()
		return fmt.Errorf("recovery package: cannot write %s", path)
	}
	if _, err := temporary.Write(payload); err != nil {
		discard()
		return fmt.Errorf("recovery package: cannot write %s", path)
	}
	if err := temporary.Sync(); err != nil {
		discard()
		return fmt.Errorf("recovery package: cannot write %s", path)
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("recovery package: cannot write %s", path)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("recovery package: cannot write %s", path)
	}
	return nil
}
