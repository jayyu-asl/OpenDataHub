package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/jayyu-asl/OpenDataHub/internal/ui"
)

const (
	DefaultBasePath         = "/"
	DefaultHostContractPath = "/etc/odh-manager/conf/host-contract.json"
	EnvDatabaseDSN          = "ODH_DATABASE_DSN"
	EnvKeystorePassphrase   = "ODH_KEYSTORE_PASSPHRASE"

	DefaultSessionIdle     = 15 * time.Minute
	DefaultSessionAbsolute = 12 * time.Hour
	DefaultBootstrapTTL    = 60 * time.Minute
	DefaultCookieSecure    = true

	DefaultEpochLease     = 30 * time.Second
	DefaultEpochHeartbeat = 10 * time.Second

	DefaultRetryMaxAutomatic = 2
)

type Database struct {
	DSN string `yaml:"dsn"`
}

type HostContract struct {
	Path string `yaml:"path"`
}

type RoleManifest struct {
	Path       string `yaml:"path"`
	SchemaPath string `yaml:"schema_path"`
}

type Definitions struct {
	Path       string `yaml:"path"`
	SchemaPath string `yaml:"schema_path"`
}

type DistributionManifest struct {
	Path       string `yaml:"path"`
	SchemaPath string `yaml:"schema_path"`
	MediaRoot  string `yaml:"media_root"`
}

type Keystore struct {
	Path string `yaml:"path"`
}

type Bootstrap struct {
	SSHKeyPath string `yaml:"ssh_key_path"`
	Port       *int   `yaml:"port"`
}

type Controller struct {
	DNSName string `yaml:"dns_name"`
}

type Agent struct {
	Listen string `yaml:"listen"`
}

type Auth struct {
	SessionIdle     *time.Duration `yaml:"session_idle"`
	SessionAbsolute *time.Duration `yaml:"session_absolute"`
	CookieSecure    *bool          `yaml:"cookie_secure"`
	BootstrapTTL    *time.Duration `yaml:"bootstrap_ttl"`
}

type AuthPolicy struct {
	SessionIdle     time.Duration
	SessionAbsolute time.Duration
	BootstrapTTL    time.Duration
	CookieSecure    bool
}

type Epoch struct {
	Lease     *time.Duration `yaml:"lease"`
	Heartbeat *time.Duration `yaml:"heartbeat"`
}

type EpochPolicy struct {
	Lease     time.Duration
	Heartbeat time.Duration
}

type Retry struct {
	MaxAutomatic *int `yaml:"max_automatic"`
}

type RetryPolicy struct {
	MaxAutomatic int
}

type Config struct {
	Listen               string               `yaml:"listen"`
	BasePath             string               `yaml:"base_path"`
	StateDir             string               `yaml:"state_dir"`
	Database             Database             `yaml:"database"`
	HostContract         HostContract         `yaml:"host_contract"`
	RoleManifest         RoleManifest         `yaml:"role_manifest"`
	Definitions          Definitions          `yaml:"definitions"`
	DistributionManifest DistributionManifest `yaml:"distribution_manifest"`
	Keystore             Keystore             `yaml:"keystore"`
	Controller           Controller           `yaml:"controller"`
	Agent                Agent                `yaml:"agent"`
	Auth                 Auth                 `yaml:"auth"`
	Epoch                Epoch                `yaml:"epoch"`
	Retry                Retry                `yaml:"retry"`
	Bootstrap            Bootstrap            `yaml:"bootstrap"`
}

type keys map[string]keys

var knownKeys = keys{
	"listen":                {},
	"base_path":             {},
	"state_dir":             {},
	"database":              keys{"dsn": {}},
	"host_contract":         keys{"path": {}},
	"role_manifest":         keys{"path": {}, "schema_path": {}},
	"definitions":           keys{"path": {}, "schema_path": {}},
	"distribution_manifest": keys{"path": {}, "schema_path": {}, "media_root": {}},
	"keystore":              keys{"path": {}},
	"bootstrap":             keys{"ssh_key_path": {}, "port": {}},
	"controller":            keys{"dns_name": {}},
	"agent":                 keys{"listen": {}},
	"auth": keys{
		"session_idle":     {},
		"session_absolute": {},
		"cookie_secure":    {},
		"bootstrap_ttl":    {},
	},
	"epoch": keys{
		"lease":     {},
		"heartbeat": {},
	},
	"retry": keys{
		"max_automatic": {},
	},
}

func Load(path string) (Config, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: cannot read config file %s", path)
	}

	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return Config{}, fmt.Errorf("config: cannot parse config file")
	}

	var problems []string
	walk(&document, "", knownKeys, &problems)
	if len(problems) > 0 {
		return Config{}, fmt.Errorf("%s", problems[0])
	}

	var cfg Config
	if err := yaml.Unmarshal(source, &cfg); err != nil {
		return Config{}, fmt.Errorf("config: cannot parse config file")
	}

	cfg.applyDefaults()
	cfg.applyEnvironment()

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.BasePath == "" {
		c.BasePath = DefaultBasePath
	}
	if base, err := ui.NormalizeBasePath(c.BasePath); err == nil {
		c.BasePath = base
	}
	if c.HostContract.Path == "" {
		c.HostContract.Path = DefaultHostContractPath
	}
	if c.Auth.SessionIdle == nil {
		idle := DefaultSessionIdle
		c.Auth.SessionIdle = &idle
	}
	if c.Auth.SessionAbsolute == nil {
		absolute := DefaultSessionAbsolute
		c.Auth.SessionAbsolute = &absolute
	}
	if c.Auth.BootstrapTTL == nil {
		ttl := DefaultBootstrapTTL
		c.Auth.BootstrapTTL = &ttl
	}
	if c.Auth.CookieSecure == nil {
		secure := DefaultCookieSecure
		c.Auth.CookieSecure = &secure
	}
	if c.Epoch.Lease == nil {
		lease := DefaultEpochLease
		c.Epoch.Lease = &lease
	}
	if c.Epoch.Heartbeat == nil {
		heartbeat := DefaultEpochHeartbeat
		c.Epoch.Heartbeat = &heartbeat
	}
	if c.Retry.MaxAutomatic == nil {
		automatic := DefaultRetryMaxAutomatic
		c.Retry.MaxAutomatic = &automatic
	}
}

func (c *Config) applyEnvironment() {
	if dsn := os.Getenv(EnvDatabaseDSN); dsn != "" {
		c.Database.DSN = dsn
	}
}

func (c Config) validate() error {
	if c.Listen == "" {
		return fmt.Errorf("config: missing required field listen")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("config: invalid value for listen")
	}
	if port, err := portOf(c.Listen); err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("config: invalid value for listen")
	}

	if c.StateDir == "" {
		return fmt.Errorf("config: missing required field state_dir")
	}
	if !filepath.IsAbs(c.StateDir) {
		return fmt.Errorf("config: invalid value for state_dir")
	}

	if c.Database.DSN == "" {
		return fmt.Errorf("config: missing required field database.dsn")
	}

	if _, err := ui.NormalizeBasePath(c.BasePath); err != nil {
		return fmt.Errorf("config: invalid value for base_path")
	}

	if !filepath.IsAbs(c.HostContract.Path) {
		return fmt.Errorf("config: invalid value for host_contract.path")
	}

	if err := checkManifestBlock("role_manifest", c.RoleManifest.Path, c.RoleManifest.SchemaPath); err != nil {
		return err
	}
	if err := checkManifestBlock("definitions", c.Definitions.Path, c.Definitions.SchemaPath); err != nil {
		return err
	}
	if err := checkManifestBlock("distribution_manifest", c.DistributionManifest.Path, c.DistributionManifest.SchemaPath); err != nil {
		return err
	}
	if c.DistributionManifest.MediaRoot != "" && !filepath.IsAbs(c.DistributionManifest.MediaRoot) {
		return fmt.Errorf("config: invalid value for distribution_manifest.media_root")
	}
	if (c.RoleManifest.Path != "") != (c.DistributionManifest.Path != "") {
		return fmt.Errorf("config: role_manifest and distribution_manifest are configured together or not at all")
	}

	if c.Keystore.Path == "" {
		return fmt.Errorf("keystore: missing required field keystore.path")
	}
	if !filepath.IsAbs(c.Keystore.Path) {
		return fmt.Errorf("config: invalid value for keystore.path")
	}

	if c.Bootstrap.SSHKeyPath != "" && !filepath.IsAbs(c.Bootstrap.SSHKeyPath) {
		return fmt.Errorf("config: invalid value for bootstrap.ssh_key_path")
	}
	if c.Bootstrap.Port != nil && (*c.Bootstrap.Port < 1 || *c.Bootstrap.Port > 65535) {
		return fmt.Errorf("config: invalid value for bootstrap.port")
	}

	if c.Controller.DNSName == "" {
		return fmt.Errorf("keystore: missing required field controller.dns_name")
	}
	if !validDNSName(c.Controller.DNSName) {
		return fmt.Errorf("config: invalid value for controller.dns_name")
	}

	if c.Agent.Listen == "" {
		return fmt.Errorf("config: missing required field agent.listen")
	}
	if _, _, err := net.SplitHostPort(c.Agent.Listen); err != nil {
		return fmt.Errorf("config: invalid value for agent.listen")
	}
	if port, err := portOf(c.Agent.Listen); err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("config: invalid value for agent.listen")
	}

	if *c.Auth.SessionIdle <= 0 {
		return fmt.Errorf("config: invalid value for auth.session_idle")
	}
	if *c.Auth.SessionAbsolute <= 0 {
		return fmt.Errorf("config: invalid value for auth.session_absolute")
	}
	if *c.Auth.SessionIdle >= *c.Auth.SessionAbsolute {
		return fmt.Errorf("config: invalid value for auth.session_idle: it must be shorter than auth.session_absolute")
	}
	if *c.Auth.BootstrapTTL <= 0 {
		return fmt.Errorf("config: invalid value for auth.bootstrap_ttl")
	}
	if *c.Epoch.Lease <= 0 {
		return fmt.Errorf("config: invalid value for epoch.lease")
	}
	if *c.Epoch.Heartbeat <= 0 {
		return fmt.Errorf("config: invalid value for epoch.heartbeat")
	}
	if *c.Epoch.Heartbeat >= *c.Epoch.Lease {
		return fmt.Errorf("config: invalid value for epoch.heartbeat: it must be shorter than epoch.lease")
	}
	if *c.Retry.MaxAutomatic <= 0 {
		return fmt.Errorf("config: invalid value for retry.max_automatic")
	}
	return nil
}

func (a Auth) Policy() AuthPolicy {
	policy := AuthPolicy{}
	if a.SessionIdle != nil {
		policy.SessionIdle = *a.SessionIdle
	}
	if a.SessionAbsolute != nil {
		policy.SessionAbsolute = *a.SessionAbsolute
	}
	if a.BootstrapTTL != nil {
		policy.BootstrapTTL = *a.BootstrapTTL
	}
	if a.CookieSecure != nil {
		policy.CookieSecure = *a.CookieSecure
	}
	return policy
}

func validDNSName(name string) bool {
	if name == "" || strings.TrimSpace(name) != name {
		return false
	}
	return !strings.ContainsAny(name, " /:")
}

func checkManifestBlock(name, path, schema string) error {
	if path == "" && schema == "" {
		return nil
	}
	if path == "" || schema == "" {
		return fmt.Errorf("config: %s needs both path and schema_path", name)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("config: invalid value for %s.path", name)
	}
	if !filepath.IsAbs(schema) {
		return fmt.Errorf("config: invalid value for %s.schema_path", name)
	}
	return nil
}

func (e Epoch) Policy() EpochPolicy {
	policy := EpochPolicy{}
	if e.Lease != nil {
		policy.Lease = *e.Lease
	}
	if e.Heartbeat != nil {
		policy.Heartbeat = *e.Heartbeat
	}
	return policy
}

func (r Retry) Policy() RetryPolicy {
	policy := RetryPolicy{MaxAutomatic: DefaultRetryMaxAutomatic}
	if r.MaxAutomatic != nil {
		policy.MaxAutomatic = *r.MaxAutomatic
	}
	return policy
}

func portOf(listen string) (int, error) {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(port)
}

func walk(node *yaml.Node, prefix string, known keys, problems *[]string) {
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return
		}
		walk(node.Content[0], prefix, known, problems)
		return
	}
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		walk(node.Alias, prefix, known, problems)
		return
	}
	if node.Kind != yaml.MappingNode {
		if prefix == "" {
			*problems = append(*problems, "config: cannot parse config file")
			return
		}
		*problems = append(*problems, fmt.Sprintf("config: invalid value for %s", prefix))
		return
	}

	for index := 0; index+1 < len(node.Content); index += 2 {
		key := node.Content[index].Value
		value := node.Content[index+1]
		dotted := key
		if prefix != "" {
			dotted = prefix + "." + key
		}
		children, accepted := known[key]
		if !accepted {
			*problems = append(*problems, fmt.Sprintf("config: unknown key %s", dotted))
			continue
		}
		if len(children) == 0 {
			if value.Kind != yaml.ScalarNode {
				*problems = append(*problems, fmt.Sprintf("config: invalid value for %s", dotted))
			}
			continue
		}
		walk(value, dotted, children, problems)
	}
}
