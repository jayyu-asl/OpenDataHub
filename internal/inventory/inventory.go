package inventory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/pki"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	StateInventory = "inventory"
	StateEnrolled  = "enrolled"
	StateRevoked   = "revoked"

	TokenLifetime = 60 * time.Minute

	actionClusterCreate = "inventory_cluster_create"
	actionHostCreate    = "inventory_host_create"
	actionTokenIssue    = "enrollment_token_issue"
	actionHostRevoke    = "host_revoke"

	objectCluster         = "cluster"
	objectHost            = "host"
	objectEnrollmentToken = "enrollment_token"
	stateCreated          = "created"
	stateIssued           = "issued"
	managerScope          = "*"
	reasonClusterExists   = "cluster_exists"
	reasonHostExists      = "host_exists"
	reasonClusterNotFound = "cluster_not_found"
	reasonHostNotFound    = "host_not_found"
	reasonMalformed       = "malformed"
	reasonDuplicate       = "duplicate"
	tokenBytes            = 32
)

var (
	ErrNoDatabase = errors.New("inventory: the management database is not open")
	ErrNoEpoch    = errors.New("inventory: the controller epoch authority is not available")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Options struct {
	DB    *store.DB
	Epoch EpochAuthority
}

type Service struct {
	db     *store.DB
	engine store.Engine
	epoch  EpochAuthority
}

type Cluster struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type IntendedRole struct {
	Role     string `json:"role"`
	Instance string `json:"instance"`
}

type Host struct {
	HostID                string         `json:"host_id"`
	Cluster               string         `json:"cluster"`
	DNSName               string         `json:"dns_name"`
	SSHHostKeyFingerprint string         `json:"ssh_host_key_fingerprint"`
	State                 string         `json:"state"`
	IntendedRoles         []IntendedRole `json:"intended_roles"`
	AgentID               *string        `json:"agent_id" jsonschema:"nullable"`
	AgentVersion          *string        `json:"agent_version" jsonschema:"nullable"`
	LastSeenAt            *time.Time     `json:"last_seen_at" jsonschema:"nullable"`
	EnrolledAt            *time.Time     `json:"enrolled_at" jsonschema:"nullable"`
	Certificate           *Certificate   `json:"certificate" jsonschema:"nullable"`
}

type Certificate struct {
	Serial       string    `json:"serial"`
	Generation   int       `json:"generation"`
	NotAfter     time.Time `json:"not_after"`
	RenewalDueAt time.Time `json:"renewal_due_at"`
	State        string    `json:"state"`
}

type Revocation struct {
	HostID         string    `json:"host_id"`
	State          string    `json:"state"`
	RevokedAt      time.Time `json:"revoked_at"`
	AlreadyRevoked bool      `json:"already_revoked"`
}

type IssuedToken struct {
	TokenID   string    `json:"token_id"`
	HostID    string    `json:"host_id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Epoch == nil {
		return nil, ErrNoEpoch
	}
	return &Service{db: opts.DB, engine: opts.DB.Engine(), epoch: opts.Epoch}, nil
}

func (s *Service) CreateCluster(ctx context.Context, principal api.Principal, name string) (Cluster, error) {
	if name == "" {
		return Cluster{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "name"})
	}

	var created Cluster
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		query := store.Bind(s.engine, "INSERT INTO cluster (name) VALUES (?)")
		if _, err := tx.ExecContext(ctx, query, name); err != nil {
			if store.IsDuplicateKey(err) {
				return api.Deny(api.CodeConflict, map[string]string{"reason": reasonClusterExists})
			}
			return fmt.Errorf("inventory: cannot create the cluster: %w", err)
		}
		var err error
		created, err = readCluster(ctx, tx, s.engine, name)
		if err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           principal.Identity,
			Effective:       principal.Effective,
			Scope:           managerScope,
			Action:          actionClusterCreate,
			ObjectType:      objectCluster,
			ObjectID:        name,
			NewState:        stateCreated,
			ControllerEpoch: s.epoch.Value(),
			Detail:          map[string]any{"cross_cluster_impact": true},
		})
	})
	if err != nil {
		return Cluster{}, err
	}
	return created, nil
}

func (s *Service) ListClusters(ctx context.Context, principal api.Principal) ([]Cluster, error) {
	rows, err := s.db.SQL().QueryContext(ctx, "SELECT name, created_at FROM cluster ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("inventory: cannot list the clusters: %w", err)
	}
	defer func() { _ = rows.Close() }()

	clusters := make([]Cluster, 0)
	for rows.Next() {
		var cluster Cluster
		if err := rows.Scan(&cluster.Name, &cluster.CreatedAt); err != nil {
			return nil, fmt.Errorf("inventory: cannot read a cluster: %w", err)
		}
		cluster.CreatedAt = cluster.CreatedAt.UTC()
		if visible(principal.Grants, cluster.Name) {
			clusters = append(clusters, cluster)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: cannot list the clusters: %w", err)
	}
	return clusters, nil
}

func (s *Service) CreateHost(ctx context.Context, principal api.Principal, cluster, dnsName, fingerprint string, intended []IntendedRole) (Host, error) {
	switch {
	case cluster == "":
		return Host{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "cluster"})
	case dnsName == "":
		return Host{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "dns_name"})
	case fingerprint == "":
		return Host{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "ssh_host_key_fingerprint"})
	}
	if err := checkIntendedRoles(intended); err != nil {
		return Host{}, err
	}

	hostID, err := randomIdentifier("host-")
	if err != nil {
		return Host{}, err
	}

	var created Host
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		present, err := clusterPresent(ctx, tx, s.engine, cluster)
		if err != nil {
			return err
		}
		if !present {
			return api.Deny(api.CodeNotFound, map[string]string{"reason": reasonClusterNotFound})
		}

		query := store.Bind(s.engine, "INSERT INTO host (host_id, cluster_name, dns_name, ssh_host_key_fingerprint, state) VALUES (?, ?, ?, ?, ?)")
		if _, err := tx.ExecContext(ctx, query, hostID, cluster, dnsName, fingerprint, StateInventory); err != nil {
			if store.IsDuplicateKey(err) {
				return api.Deny(api.CodeConflict, map[string]string{"reason": reasonHostExists})
			}
			return fmt.Errorf("inventory: cannot create the host: %w", err)
		}
		insertRole := store.Bind(s.engine, "INSERT INTO host_intended_role (host_id, role, instance) VALUES (?, ?, ?)")
		for _, role := range intended {
			if _, err := tx.ExecContext(ctx, insertRole, hostID, role.Role, role.Instance); err != nil {
				return fmt.Errorf("inventory: cannot record the intended role: %w", err)
			}
		}
		created, err = readHost(ctx, tx, s.engine, cluster, hostID)
		if err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           principal.Identity,
			Effective:       principal.Effective,
			Scope:           cluster,
			Action:          actionHostCreate,
			ObjectType:      objectHost,
			ObjectID:        hostID,
			NewState:        StateInventory,
			ControllerEpoch: s.epoch.Value(),
			Detail: map[string]any{
				"dns_name":       dnsName,
				"fingerprint":    fingerprint,
				"intended_roles": intendedRoleReferences(intended),
			},
		})
	})
	if err != nil {
		return Host{}, err
	}
	return created, nil
}

func (s *Service) ListHosts(ctx context.Context, cluster string) ([]Host, error) {
	query := store.Bind(s.engine, `SELECT host_id, cluster_name, dns_name, ssh_host_key_fingerprint, state, agent_id, agent_version, last_seen_at, enrolled_at
FROM host WHERE cluster_name = ? ORDER BY dns_name`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster)
	if err != nil {
		return nil, fmt.Errorf("inventory: cannot list the hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hosts := make([]Host, 0)
	for rows.Next() {
		host, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, host)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: cannot list the hosts: %w", err)
	}

	intended, err := s.intendedRoles(ctx, cluster)
	if err != nil {
		return nil, err
	}

	certificates, err := s.currentCertificates(ctx, cluster)
	if err != nil {
		return nil, err
	}
	for index := range hosts {
		if roles, found := intended[hosts[index].HostID]; found {
			hosts[index].IntendedRoles = roles
		}
		hosts[index].Certificate = certificates[hosts[index].HostID]
	}
	return hosts, nil
}

func (s *Service) intendedRoles(ctx context.Context, cluster string) (map[string][]IntendedRole, error) {
	query := store.Bind(s.engine, `SELECT r.host_id, r.role, r.instance
FROM host_intended_role r JOIN host h ON h.host_id = r.host_id
WHERE h.cluster_name = ? ORDER BY r.host_id, r.role, r.instance`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster)
	if err != nil {
		return nil, fmt.Errorf("inventory: cannot read the intended roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	intended := map[string][]IntendedRole{}
	for rows.Next() {
		var hostID string
		var role IntendedRole
		if err := rows.Scan(&hostID, &role.Role, &role.Instance); err != nil {
			return nil, fmt.Errorf("inventory: cannot read an intended role: %w", err)
		}
		intended[hostID] = append(intended[hostID], role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: cannot read the intended roles: %w", err)
	}
	return intended, nil
}

func (s *Service) currentCertificates(ctx context.Context, cluster string) (map[string]*Certificate, error) {
	query := store.Bind(s.engine, `SELECT c.host_id, c.serial, c.generation, c.not_before, c.not_after, CURRENT_TIMESTAMP(6)
FROM agent_certificate c JOIN host h ON h.host_id = c.host_id
WHERE h.cluster_name = ? AND c.superseded_at IS NULL AND c.revoked_at IS NULL`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster)
	if err != nil {
		return nil, fmt.Errorf("inventory: cannot read the host certificates: %w", err)
	}
	defer func() { _ = rows.Close() }()

	certificates := map[string]*Certificate{}
	for rows.Next() {
		var hostID string
		var certificate Certificate
		var notBefore time.Time
		var now time.Time
		if err := rows.Scan(&hostID, &certificate.Serial, &certificate.Generation, &notBefore, &certificate.NotAfter, &now); err != nil {
			return nil, fmt.Errorf("inventory: cannot read a host certificate: %w", err)
		}
		certificate.NotAfter = certificate.NotAfter.UTC()
		now = now.UTC()
		certificate.RenewalDueAt = pki.RenewalDueAt(notBefore.UTC(), certificate.NotAfter)
		certificate.State = pki.State(now, notBefore.UTC(), certificate.NotAfter)

		existing, found := certificates[hostID]
		if found && !certificate.NotAfter.After(existing.NotAfter) {
			continue
		}
		current := certificate
		certificates[hostID] = &current
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: cannot read the host certificates: %w", err)
	}
	return certificates, nil
}

func (s *Service) RevokeHost(ctx context.Context, principal api.Principal, cluster, hostID string) (Revocation, error) {
	switch {
	case cluster == "":
		return Revocation{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "cluster"})
	case hostID == "":
		return Revocation{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "host"})
	}

	var revocation Revocation
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		state, already, err := readHostForRevocation(ctx, tx, s.engine, cluster, hostID)
		if err != nil {
			return err
		}
		if state == "" {
			return api.Deny(api.CodeNotFound, map[string]string{"reason": reasonHostNotFound})
		}

		if !already {
			query := store.Bind(s.engine, "UPDATE host SET state = ?, revoked_at = CURRENT_TIMESTAMP(6) WHERE host_id = ? AND cluster_name = ?")
			if _, err := tx.ExecContext(ctx, query, StateRevoked, hostID, cluster); err != nil {
				return fmt.Errorf("inventory: cannot revoke the host: %w", err)
			}
		}
		query := store.Bind(s.engine, "UPDATE agent_certificate SET revoked_at = CURRENT_TIMESTAMP(6) WHERE host_id = ? AND revoked_at IS NULL")
		if _, err := tx.ExecContext(ctx, query, hostID); err != nil {
			return fmt.Errorf("inventory: cannot revoke the host certificates: %w", err)
		}

		revokedAt, err := readHostRevocation(ctx, tx, s.engine, hostID)
		if err != nil {
			return err
		}
		revocation = Revocation{HostID: hostID, State: StateRevoked, RevokedAt: revokedAt, AlreadyRevoked: already}

		detail := map[string]any{"already_revoked": already}
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           principal.Identity,
			Effective:       principal.Effective,
			Scope:           cluster,
			Action:          actionHostRevoke,
			ObjectType:      objectHost,
			ObjectID:        hostID,
			PrevState:       state,
			NewState:        StateRevoked,
			ControllerEpoch: s.epoch.Value(),
			Detail:          detail,
		})
	})
	if err != nil {
		return Revocation{}, err
	}
	return revocation, nil
}

func readHostForRevocation(ctx context.Context, tx *sql.Tx, engine store.Engine, cluster, hostID string) (string, bool, error) {
	var state string
	var revokedAt sql.NullTime
	query := store.Bind(engine, "SELECT state, revoked_at FROM host WHERE cluster_name = ? AND host_id = ? FOR UPDATE")
	err := tx.QueryRowContext(ctx, query, cluster, hostID).Scan(&state, &revokedAt)
	switch {
	case err == sql.ErrNoRows:
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("inventory: cannot read the host: %w", err)
	}
	return state, state == StateRevoked || revokedAt.Valid, nil
}

func readHostRevocation(ctx context.Context, tx *sql.Tx, engine store.Engine, hostID string) (time.Time, error) {
	var revokedAt sql.NullTime
	query := store.Bind(engine, "SELECT revoked_at FROM host WHERE host_id = ?")
	if err := tx.QueryRowContext(ctx, query, hostID).Scan(&revokedAt); err != nil {
		return time.Time{}, fmt.Errorf("inventory: cannot read the host revocation: %w", err)
	}
	if !revokedAt.Valid {
		return time.Time{}, fmt.Errorf("inventory: the host carries no revocation time")
	}
	return revokedAt.Time.UTC(), nil
}

func (s *Service) IssueEnrollmentToken(ctx context.Context, principal api.Principal, cluster, hostID string) (IssuedToken, error) {
	tokenID, err := randomIdentifier("token-")
	if err != nil {
		return IssuedToken{}, err
	}
	raw, err := randomToken()
	if err != nil {
		return IssuedToken{}, err
	}

	var issued IssuedToken
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		present, err := clusterPresent(ctx, tx, s.engine, cluster)
		if err != nil {
			return err
		}
		if !present {
			return api.Deny(api.CodeNotFound, map[string]string{"reason": reasonClusterNotFound})
		}
		found, err := hostPresent(ctx, tx, s.engine, cluster, hostID)
		if err != nil {
			return err
		}
		if !found {
			return api.Deny(api.CodeNotFound, map[string]string{"reason": reasonHostNotFound})
		}

		query := store.Bind(s.engine, "INSERT INTO enrollment_token (token_id, token_hash, host_id, expires_at) VALUES (?, ?, ?, "+expiryExpression(s.engine)+")")
		if _, err := tx.ExecContext(ctx, query, tokenID, hashToken(raw), hostID); err != nil {
			return fmt.Errorf("inventory: cannot issue the enrollment token: %w", err)
		}
		var expiresAt time.Time
		read := store.Bind(s.engine, "SELECT expires_at FROM enrollment_token WHERE token_id = ?")
		if err := tx.QueryRowContext(ctx, read, tokenID).Scan(&expiresAt); err != nil {
			return fmt.Errorf("inventory: cannot read the enrollment token: %w", err)
		}
		issued = IssuedToken{TokenID: tokenID, HostID: hostID, Token: raw, ExpiresAt: expiresAt.UTC()}
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           principal.Identity,
			Effective:       principal.Effective,
			Scope:           cluster,
			Action:          actionTokenIssue,
			ObjectType:      objectEnrollmentToken,
			ObjectID:        tokenID,
			NewState:        stateIssued,
			ControllerEpoch: s.epoch.Value(),
			Detail: map[string]any{
				"host_id":    hostID,
				"expires_at": issued.ExpiresAt.Format(time.RFC3339Nano),
			},
		})
	})
	if err != nil {
		return IssuedToken{}, err
	}
	return issued, nil
}

func visible(grants []api.Grant, cluster string) bool {
	for _, grant := range grants {
		if grant.Scope == managerScope || grant.Scope == cluster {
			return true
		}
	}
	return false
}

func clusterPresent(ctx context.Context, tx *sql.Tx, engine store.Engine, cluster string) (bool, error) {
	var present int
	query := store.Bind(engine, "SELECT CASE WHEN EXISTS (SELECT 1 FROM cluster WHERE name = ?) THEN 1 ELSE 0 END")
	if err := tx.QueryRowContext(ctx, query, cluster).Scan(&present); err != nil {
		return false, fmt.Errorf("inventory: cannot read the cluster: %w", err)
	}
	return present == 1, nil
}

func hostPresent(ctx context.Context, tx *sql.Tx, engine store.Engine, cluster, hostID string) (bool, error) {
	var present int
	query := store.Bind(engine, "SELECT CASE WHEN EXISTS (SELECT 1 FROM host WHERE host_id = ? AND cluster_name = ?) THEN 1 ELSE 0 END")
	if err := tx.QueryRowContext(ctx, query, hostID, cluster).Scan(&present); err != nil {
		return false, fmt.Errorf("inventory: cannot read the host: %w", err)
	}
	return present == 1, nil
}

func readCluster(ctx context.Context, tx *sql.Tx, engine store.Engine, name string) (Cluster, error) {
	var cluster Cluster
	query := store.Bind(engine, "SELECT name, created_at FROM cluster WHERE name = ?")
	if err := tx.QueryRowContext(ctx, query, name).Scan(&cluster.Name, &cluster.CreatedAt); err != nil {
		return Cluster{}, fmt.Errorf("inventory: cannot read the cluster: %w", err)
	}
	cluster.CreatedAt = cluster.CreatedAt.UTC()
	return cluster, nil
}

func readHost(ctx context.Context, tx *sql.Tx, engine store.Engine, cluster, hostID string) (Host, error) {
	query := store.Bind(engine, `SELECT host_id, cluster_name, dns_name, ssh_host_key_fingerprint, state, agent_id, agent_version, last_seen_at, enrolled_at
FROM host WHERE cluster_name = ? AND host_id = ?`)
	host, err := scanHost(tx.QueryRowContext(ctx, query, cluster, hostID))
	if err != nil {
		return Host{}, err
	}
	roles, err := readIntendedRoles(ctx, tx, engine, hostID)
	if err != nil {
		return Host{}, err
	}
	host.IntendedRoles = roles
	return host, nil
}

func readIntendedRoles(ctx context.Context, tx *sql.Tx, engine store.Engine, hostID string) ([]IntendedRole, error) {
	query := store.Bind(engine, "SELECT role, instance FROM host_intended_role WHERE host_id = ? ORDER BY role, instance")
	rows, err := tx.QueryContext(ctx, query, hostID)
	if err != nil {
		return nil, fmt.Errorf("inventory: cannot read the intended roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	roles := make([]IntendedRole, 0)
	for rows.Next() {
		var role IntendedRole
		if err := rows.Scan(&role.Role, &role.Instance); err != nil {
			return nil, fmt.Errorf("inventory: cannot read an intended role: %w", err)
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: cannot read the intended roles: %w", err)
	}
	return roles, nil
}

func checkIntendedRoles(intended []IntendedRole) error {
	seen := make(map[string]bool, len(intended))
	for _, role := range intended {
		if !effect.Literal(role.Role) || (role.Instance != "" && !effect.Literal(role.Instance)) {
			return api.Deny(api.CodeInvalidRequest, map[string]string{"field": "intended_roles", "reason": reasonMalformed})
		}
		reference := role.Role + "/" + role.Instance
		if seen[reference] {
			return api.Deny(api.CodeInvalidRequest, map[string]string{"field": "intended_roles", "reason": reasonDuplicate})
		}
		seen[reference] = true
	}
	return nil
}

func intendedRoleReferences(intended []IntendedRole) []string {
	references := make([]string, 0, len(intended))
	for _, role := range intended {
		references = append(references, role.Role+"/"+role.Instance)
	}
	return references
}

type scanner interface {
	Scan(...any) error
}

func scanHost(row scanner) (Host, error) {
	var host Host
	var agentID, agentVersion sql.NullString
	var lastSeen, enrolledAt sql.NullTime
	if err := row.Scan(&host.HostID, &host.Cluster, &host.DNSName, &host.SSHHostKeyFingerprint, &host.State, &agentID, &agentVersion, &lastSeen, &enrolledAt); err != nil {
		return Host{}, fmt.Errorf("inventory: cannot read a host: %w", err)
	}
	host.IntendedRoles = []IntendedRole{}
	if agentID.Valid {
		host.AgentID = &agentID.String
	}
	if agentVersion.Valid {
		host.AgentVersion = &agentVersion.String
	}
	if lastSeen.Valid {
		utc := lastSeen.Time.UTC()
		host.LastSeenAt = &utc
	}
	if enrolledAt.Valid {
		utc := enrolledAt.Time.UTC()
		host.EnrolledAt = &utc
	}
	return host, nil
}

func expiryExpression(engine store.Engine) string {
	if engine == store.EnginePostgres {
		return "CURRENT_TIMESTAMP(6) + INTERVAL '60 minutes'"
	}
	return "DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL 60 MINUTE)"
}

func randomIdentifier(prefix string) (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("inventory: cannot draw an identifier: %w", err)
	}
	return prefix + hex.EncodeToString(buffer), nil
}

func randomToken() (string, error) {
	buffer := make([]byte, tokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("inventory: cannot draw an enrollment token: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}

func hashToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}
