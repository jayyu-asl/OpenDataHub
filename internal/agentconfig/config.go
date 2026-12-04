package agentconfig

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DefaultHeartbeat     = 10 * time.Second
	DefaultClaim         = time.Second
	DefaultBufferEntries = 1024
)

type Manager struct {
	Address string `yaml:"address"`
}

type Config struct {
	Manager            Manager        `yaml:"manager"`
	CAPath             string         `yaml:"ca_path"`
	StateDir           string         `yaml:"state_dir"`
	Hostname           string         `yaml:"hostname"`
	SSHHostKey         string         `yaml:"ssh_host_key"`
	RoleManifest       string         `yaml:"role_manifest"`
	RoleManifestSchema string         `yaml:"role_manifest_schema"`
	Heartbeat          *time.Duration `yaml:"heartbeat"`
	Claim              *time.Duration `yaml:"claim"`
	BufferEntries      *int           `yaml:"buffer_entries"`
}

func Load(path string) (Config, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("agent config: cannot read config file %s", path)
	}

	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(source))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("agent config: cannot parse config file: %v", err)
	}

	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Heartbeat == nil {
		heartbeat := DefaultHeartbeat
		c.Heartbeat = &heartbeat
	}
	if c.Claim == nil {
		claim := DefaultClaim
		c.Claim = &claim
	}
	if c.BufferEntries == nil {
		entries := DefaultBufferEntries
		c.BufferEntries = &entries
	}
}

func (c Config) validate() error {
	if c.Manager.Address == "" {
		return fmt.Errorf("agent config: missing required field manager.address")
	}
	if _, _, err := net.SplitHostPort(c.Manager.Address); err != nil {
		return fmt.Errorf("agent config: invalid value for manager.address")
	}
	if c.CAPath == "" {
		return fmt.Errorf("agent config: missing required field ca_path")
	}
	if !filepath.IsAbs(c.CAPath) {
		return fmt.Errorf("agent config: invalid value for ca_path")
	}
	if c.StateDir == "" {
		return fmt.Errorf("agent config: missing required field state_dir")
	}
	if !filepath.IsAbs(c.StateDir) {
		return fmt.Errorf("agent config: invalid value for state_dir")
	}
	if c.RoleManifest == "" {
		return fmt.Errorf("agent config: missing required field role_manifest")
	}
	if !filepath.IsAbs(c.RoleManifest) {
		return fmt.Errorf("agent config: invalid value for role_manifest")
	}
	if c.RoleManifestSchema == "" {
		return fmt.Errorf("agent config: missing required field role_manifest_schema")
	}
	if !filepath.IsAbs(c.RoleManifestSchema) {
		return fmt.Errorf("agent config: invalid value for role_manifest_schema")
	}
	if c.Heartbeat == nil || *c.Heartbeat <= 0 {
		return fmt.Errorf("agent config: invalid value for heartbeat")
	}
	if c.Claim == nil || *c.Claim <= 0 {
		return fmt.Errorf("agent config: invalid value for claim")
	}
	if c.BufferEntries == nil || *c.BufferEntries <= 0 {
		return fmt.Errorf("agent config: invalid value for buffer_entries")
	}
	return nil
}

func (c Config) HeartbeatInterval() time.Duration {
	if c.Heartbeat == nil {
		return DefaultHeartbeat
	}
	return *c.Heartbeat
}

func (c Config) ClaimInterval() time.Duration {
	if c.Claim == nil {
		return DefaultClaim
	}
	return *c.Claim
}

func (c Config) BufferSize() int {
	if c.BufferEntries == nil {
		return DefaultBufferEntries
	}
	return *c.BufferEntries
}

func (c Config) ServerName() string {
	host, _, err := net.SplitHostPort(c.Manager.Address)
	if err != nil {
		return c.Manager.Address
	}
	return host
}
