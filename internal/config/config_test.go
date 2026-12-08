package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/config"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "odh.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

const coreConfig = `listen: "127.0.0.1:8443"
state_dir: "/var/lib/odh"
database:
  dsn: "postgres://odh:odh@db/odh?sslmode=verify-full"
`

const identityConfig = `keystore:
  path: "/var/lib/odh/controller.age"
controller:
  dns_name: "controller.example.test"
`

const agentConfig = `agent:
  listen: "127.0.0.1:9443"
`

const validConfig = coreConfig + identityConfig + agentConfig

func TestLoadReadsAStrictConfigAndAppliesDefaults(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if cfg.Listen != "127.0.0.1:8443" {
		t.Errorf("listen = %q", cfg.Listen)
	}
	if cfg.StateDir != "/var/lib/odh" {
		t.Errorf("state dir = %q", cfg.StateDir)
	}
	if cfg.Database.DSN != "postgres://odh:odh@db/odh?sslmode=verify-full" {
		t.Errorf("dsn = %q", cfg.Database.DSN)
	}
	if cfg.BasePath != "/" {
		t.Errorf("base path = %q, want /", cfg.BasePath)
	}
	if cfg.HostContract.Path != "/etc/odh-manager/conf/host-contract.json" {
		t.Errorf("host contract path = %q, want the default", cfg.HostContract.Path)
	}
}

func TestLoadRefusesAnUnknownKeyByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "top level",
			body: validConfig + "tls:\n  cert: /etc/odh-manager/ca/tls.crt\n",
			want: "config: unknown key tls",
		},
		{
			name: "nested",
			body: `listen: "127.0.0.1:8443"
state_dir: "/var/lib/odh"
database:
  dsn: "postgres://odh:odh@db/odh"
  pool_size: 5
`,
			want: "config: unknown key database.pool_size",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an unknown key")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
			if !strings.HasPrefix(err.Error(), "config: ") {
				t.Fatalf("reason = %q, want the config: prefix", err.Error())
			}
		})
	}
}

func TestLoadRefusesMissingRequiredFieldsByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "listen",
			body: "state_dir: \"/var/lib/odh\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\n",
			want: "config: missing required field listen",
		},
		{
			name: "state dir",
			body: "listen: \"127.0.0.1:8443\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\n",
			want: "config: missing required field state_dir",
		},
		{
			name: "database dsn",
			body: "listen: \"127.0.0.1:8443\"\nstate_dir: \"/var/lib/odh\"\n",
			want: "config: missing required field database.dsn",
		},
		{
			name: "keystore path",
			body: coreConfig + agentConfig,
			want: "keystore: missing required field keystore.path",
		},
		{
			name: "controller dns name",
			body: coreConfig + agentConfig + "keystore:\n  path: \"/var/lib/odh/controller.age\"\n",
			want: "keystore: missing required field controller.dns_name",
		},
		{
			name: "agent listen",
			body: coreConfig + identityConfig,
			want: "config: missing required field agent.listen",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted a config with a missing required field")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadRefusesInvalidValuesByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "listen without a port",
			body: "listen: \"localhost\"\nstate_dir: \"/var/lib/odh\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\n",
			want: "config: invalid value for listen",
		},
		{
			name: "state dir relative",
			body: "listen: \"127.0.0.1:8443\"\nstate_dir: \"odh\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\n",
			want: "config: invalid value for state_dir",
		},
		{
			name: "listen is a list",
			body: "listen:\n  - 127.0.0.1:8443\nstate_dir: \"/var/lib/odh\"\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\n",
			want: "config: invalid value for listen",
		},
		{
			name: "base path without a leading slash",
			body: validConfig + "base_path: \"manager/\"\n",
			want: "config: invalid value for base_path",
		},
		{
			name: "base path with a dot segment",
			body: validConfig + "base_path: \"/odh/../etc/\"\n",
			want: "config: invalid value for base_path",
		},
		{
			name: "base path with a query",
			body: validConfig + "base_path: \"/odh?x=1\"\n",
			want: "config: invalid value for base_path",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid value")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadNormalizesTheBasePathToATrailingSlash(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig+"base_path: \"/odh\"\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.BasePath != "/odh/" {
		t.Fatalf("base path = %q, want /odh/", cfg.BasePath)
	}
}

func TestLoadRefusesAnUnreadableOrUnparseableFile(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	if _, err := config.Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil ||
		!strings.Contains(err.Error(), "config: cannot read config file") {
		t.Fatalf("absent file reason = %v", err)
	}

	if _, err := config.Load(writeConfig(t, "listen: [\n")); err == nil ||
		!strings.Contains(err.Error(), "config: cannot parse config file") {
		t.Fatalf("unparseable file reason = %v", err)
	}
}

func TestLoadTakesTheDatabaseDSNFromTheEnvironment(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "postgres://env:env@db/odh")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Database.DSN != "postgres://env:env@db/odh" {
		t.Fatalf("dsn = %q, want the environment override", cfg.Database.DSN)
	}
}

func TestLoadAppliesAuthDefaults(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	policy := cfg.Auth.Policy()
	if policy.SessionIdle != 15*time.Minute {
		t.Errorf("session idle = %v, want 15m", policy.SessionIdle)
	}
	if policy.SessionAbsolute != 12*time.Hour {
		t.Errorf("session absolute = %v, want 12h", policy.SessionAbsolute)
	}
	if !policy.CookieSecure {
		t.Error("cookie_secure = false, want true by default")
	}
	if policy.BootstrapTTL != 60*time.Minute {
		t.Errorf("bootstrap ttl = %v, want 60m", policy.BootstrapTTL)
	}
}

func TestLoadReadsTheAuthSection(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig+`auth:
  session_idle: 90s
  session_absolute: 2h
  cookie_secure: false
  bootstrap_ttl: 5m
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	policy := cfg.Auth.Policy()
	if policy.SessionIdle != 90*time.Second || policy.SessionAbsolute != 2*time.Hour {
		t.Fatalf("lifetimes = %v/%v", policy.SessionIdle, policy.SessionAbsolute)
	}
	if policy.CookieSecure {
		t.Fatal("cookie_secure = true, want the configured false")
	}
	if policy.BootstrapTTL != 5*time.Minute {
		t.Fatalf("bootstrap ttl = %v", policy.BootstrapTTL)
	}
}

func TestLoadRefusesABadAuthSectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown key",
			body: validConfig + "auth:\n  session_ttl: 15m\n",
			want: "config: unknown key auth.session_ttl",
		},
		{
			name: "idle is not a duration",
			body: validConfig + "auth:\n  session_idle: soon\n",
			want: "config: cannot parse config file",
		},
		{
			name: "idle is zero",
			body: validConfig + "auth:\n  session_idle: 0s\n",
			want: "config: invalid value for auth.session_idle",
		},
		{
			name: "absolute is negative",
			body: validConfig + "auth:\n  session_absolute: -1h\n",
			want: "config: invalid value for auth.session_absolute",
		},
		{
			name: "idle is not shorter than absolute",
			body: validConfig + "auth:\n  session_idle: 12h\n  session_absolute: 12h\n",
			want: "config: invalid value for auth.session_idle",
		},
		{
			name: "bootstrap ttl is zero",
			body: validConfig + "auth:\n  bootstrap_ttl: 0m\n",
			want: "config: invalid value for auth.bootstrap_ttl",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid auth section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadReadsTheKeystoreControllerAndAgentSection(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Keystore.Path != "/var/lib/odh/controller.age" {
		t.Errorf("keystore path = %q", cfg.Keystore.Path)
	}
	if cfg.Controller.DNSName != "controller.example.test" {
		t.Errorf("controller dns name = %q", cfg.Controller.DNSName)
	}
	if cfg.Agent.Listen != "127.0.0.1:9443" {
		t.Errorf("agent listen = %q", cfg.Agent.Listen)
	}
}

func TestLoadAppliesTheEpochDefaults(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	policy := cfg.Epoch.Policy()
	if policy.Lease != 30*time.Second {
		t.Errorf("epoch lease = %v, want 30s", policy.Lease)
	}
	if policy.Heartbeat != 10*time.Second {
		t.Errorf("epoch heartbeat = %v, want 10s", policy.Heartbeat)
	}
}

func TestLoadRefusesABadKeystoreOrControllerSectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown keystore key",
			body: coreConfig + agentConfig + "keystore:\n  file: /var/lib/odh/controller.age\n",
			want: "config: unknown key keystore.file",
		},
		{
			name: "unknown controller key",
			body: coreConfig + agentConfig + "controller:\n  dns: controller.example.test\n",
			want: "config: unknown key controller.dns",
		},
		{
			name: "unknown agent key",
			body: coreConfig + identityConfig + "agent:\n  address: 127.0.0.1:9443\n",
			want: "config: unknown key agent.address",
		},
		{
			name: "keystore path relative",
			body: coreConfig + agentConfig + "keystore:\n  path: controller.age\ncontroller:\n  dns_name: controller.example.test\n",
			want: "config: invalid value for keystore.path",
		},
		{
			name: "controller dns name carries a port",
			body: coreConfig + agentConfig + "keystore:\n  path: /var/lib/odh/controller.age\ncontroller:\n  dns_name: \"controller.example.test:8443\"\n",
			want: "config: invalid value for controller.dns_name",
		},
		{
			name: "agent listen without a port",
			body: coreConfig + identityConfig + "agent:\n  listen: localhost\n",
			want: "config: invalid value for agent.listen",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid keystore or controller section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadRefusesABadEpochSectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown key",
			body: validConfig + "epoch:\n  ttl: 30s\n",
			want: "config: unknown key epoch.ttl",
		},
		{
			name: "lease is zero",
			body: validConfig + "epoch:\n  lease: 0s\n",
			want: "config: invalid value for epoch.lease",
		},
		{
			name: "heartbeat is negative",
			body: validConfig + "epoch:\n  heartbeat: -1s\n",
			want: "config: invalid value for epoch.heartbeat",
		},
		{
			name: "heartbeat is not shorter than the lease",
			body: validConfig + "epoch:\n  lease: 10s\n  heartbeat: 10s\n",
			want: "config: invalid value for epoch.heartbeat",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid epoch section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadReadsTheRetrySection(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if policy := cfg.Retry.Policy(); policy.MaxAutomatic != 2 {
		t.Errorf("retry max_automatic = %d, want the default 2", policy.MaxAutomatic)
	}

	configured, err := config.Load(writeConfig(t, validConfig+"retry:\n  max_automatic: 4\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if policy := configured.Retry.Policy(); policy.MaxAutomatic != 4 {
		t.Errorf("retry max_automatic = %d, want 4", policy.MaxAutomatic)
	}
}

func TestLoadRefusesABadRetrySectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown key",
			body: validConfig + "retry:\n  attempts: 2\n",
			want: "config: unknown key retry.attempts",
		},
		{
			name: "zero automatic retries",
			body: validConfig + "retry:\n  max_automatic: 0\n",
			want: "config: invalid value for retry.max_automatic",
		},
		{
			name: "negative automatic retries",
			body: validConfig + "retry:\n  max_automatic: -1\n",
			want: "config: invalid value for retry.max_automatic",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid retry section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadReadsTheManifestSectionsTogether(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig+`role_manifest:
  path: "/etc/odh-agent/conf/role-manifest.json"
  schema_path: "/etc/odh-agent/conf/role-manifest.schema.json"
distribution_manifest:
  path: "/etc/odh-manager/conf/distribution-manifest.json"
  schema_path: "/etc/odh-manager/conf/distribution-manifest.schema.json"
  media_root: "/var/lib/odh/media"
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.RoleManifest.Path != "/etc/odh-agent/conf/role-manifest.json" || cfg.RoleManifest.SchemaPath != "/etc/odh-agent/conf/role-manifest.schema.json" {
		t.Fatalf("role manifest = %+v", cfg.RoleManifest)
	}
	if cfg.DistributionManifest.Path != "/etc/odh-manager/conf/distribution-manifest.json" || cfg.DistributionManifest.SchemaPath != "/etc/odh-manager/conf/distribution-manifest.schema.json" {
		t.Fatalf("distribution manifest = %+v", cfg.DistributionManifest)
	}
	if cfg.DistributionManifest.MediaRoot != "/var/lib/odh/media" {
		t.Fatalf("distribution media root = %q", cfg.DistributionManifest.MediaRoot)
	}
}

func TestLoadRefusesAHalfConfiguredManifestSectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "role manifest without its schema",
			body: validConfig + "role_manifest:\n  path: \"/etc/odh-agent/conf/role-manifest.json\"\n",
			want: "config: role_manifest needs both path and schema_path",
		},
		{
			name: "relative distribution schema",
			body: validConfig + `role_manifest:
  path: "/etc/odh-agent/conf/role-manifest.json"
  schema_path: "/etc/odh-agent/conf/role-manifest.schema.json"
distribution_manifest:
  path: "/etc/odh-manager/conf/distribution-manifest.json"
  schema_path: "distribution-manifest.schema.json"
`,
			want: "config: invalid value for distribution_manifest.schema_path",
		},
		{
			name: "relative distribution media root",
			body: validConfig + `role_manifest:
  path: "/etc/odh-agent/conf/role-manifest.json"
  schema_path: "/etc/odh-agent/conf/role-manifest.schema.json"
distribution_manifest:
  path: "/etc/odh-manager/conf/distribution-manifest.json"
  schema_path: "/etc/odh-manager/conf/distribution-manifest.schema.json"
  media_root: "media"
`,
			want: "config: invalid value for distribution_manifest.media_root",
		},
		{
			name: "role manifest without a distribution manifest",
			body: validConfig + `role_manifest:
  path: "/etc/odh-agent/conf/role-manifest.json"
  schema_path: "/etc/odh-agent/conf/role-manifest.schema.json"
`,
			want: "config: role_manifest and distribution_manifest are configured together or not at all",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted a half-configured manifest section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadReadsTheDefinitionsSection(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cfg, err := config.Load(writeConfig(t, validConfig+`definitions:
  path: "/usr/share/odh/definitions"
  schema_path: "/usr/share/odh/definitions/definition.schema.json"
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Definitions.Path != "/usr/share/odh/definitions" || cfg.Definitions.SchemaPath != "/usr/share/odh/definitions/definition.schema.json" {
		t.Fatalf("definitions = %+v", cfg.Definitions)
	}

	absent, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load without the section: %v", err)
	}
	if absent.Definitions.Path != "" || absent.Definitions.SchemaPath != "" {
		t.Fatalf("definitions = %+v, want the optional section to stay empty", absent.Definitions)
	}
}

func TestLoadRefusesABadDefinitionsSectionByName(t *testing.T) {
	t.Setenv(config.EnvDatabaseDSN, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "path without its schema",
			body: validConfig + "definitions:\n  path: \"/usr/share/odh/definitions\"\n",
			want: "config: definitions needs both path and schema_path",
		},
		{
			name: "schema without its path",
			body: validConfig + "definitions:\n  schema_path: \"/usr/share/odh/definition.schema.json\"\n",
			want: "config: definitions needs both path and schema_path",
		},
		{
			name: "relative path",
			body: validConfig + "definitions:\n  path: \"definitions\"\n  schema_path: \"/usr/share/odh/definition.schema.json\"\n",
			want: "config: invalid value for definitions.path",
		},
		{
			name: "relative schema",
			body: validConfig + "definitions:\n  path: \"/usr/share/odh/definitions\"\n  schema_path: \"definition.schema.json\"\n",
			want: "config: invalid value for definitions.schema_path",
		},
		{
			name: "unknown key",
			body: validConfig + "definitions:\n  directory: \"/usr/share/odh/definitions\"\n",
			want: "config: unknown key definitions.directory",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil {
				t.Fatal("load accepted an invalid definitions section")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reason = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}
