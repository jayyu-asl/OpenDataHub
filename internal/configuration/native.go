package configuration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	actionSnippet = "configuration_native_snippet"
	objectSnippet = "configuration_native_snippet"
	snippetPrefix = "snp"

	snippetColumns = `SELECT n.snippet_id, n.cluster_name, n.definition_id, n.definition_major, n.role, n.instance, n.host_id, h.dns_name, n.snippet_key, n.layer, n.snippet_value, n.value_digest, n.actor, n.recorded_at
FROM configuration_native_snippet n JOIN host h ON h.host_id = n.host_id`
)

type Snippet struct {
	SnippetID       string    `json:"snippet_id"`
	Cluster         string    `json:"cluster"`
	Definition      string    `json:"definition"`
	DefinitionMajor int       `json:"definition_major"`
	Role            string    `json:"role"`
	Instance        string    `json:"instance"`
	Host            string    `json:"host"`
	Key             string    `json:"key"`
	Layer           string    `json:"layer"`
	Value           string    `json:"value"`
	ValueDigest     string    `json:"value_digest"`
	Actor           string    `json:"actor"`
	RecordedAt      time.Time `json:"recorded_at"`

	hostID string
}

type SnippetList struct {
	Snippets []Snippet `json:"snippets"`
}

type SnippetInput struct {
	Cluster    string
	Definition string
	Role       string
	Instance   string
	Key        string
	Value      string
	Actor      string
	Effective  string
}

type SnippetKey struct {
	Cluster    string
	Definition string
	Role       string
	Instance   string
	Key        string
	Actor      string
	Effective  string
}

func ValidateNativeEntry(role definition.Role, templates Templates, instance, key, value string) *Refusal {
	if strings.TrimSpace(key) == "" {
		return &Refusal{Reason: ReasonSnippetKeyRequired, Role: role.Role, Instance: instance, Layer: LayerNative}
	}
	if strings.ContainsAny(value, "\r\n") || strings.ContainsRune(value, 0) {
		return &Refusal{Reason: ReasonWholeFileNotAdmitted, Role: role.Role, Instance: instance, Key: key, Layer: LayerNative}
	}
	return ValidateEntry(role, templates, LayerNative, instance, map[string]string{key: value})
}

func (s *Service) AddSnippet(ctx context.Context, input SnippetInput) (Snippet, error) {
	if strings.TrimSpace(input.Cluster) == "" {
		return Snippet{}, &Refusal{Reason: ReasonClusterRequired}
	}
	loaded, role, templates, err := s.roleContext(ctx, input.Definition, input.Role)
	if err != nil {
		return Snippet{}, err
	}
	if refusal := ValidateNativeEntry(role, templates, input.Instance, input.Key, input.Value); refusal != nil {
		return Snippet{}, refusal
	}
	placed, err := s.placement(ctx, input.Cluster, input.Role)
	if err != nil {
		return Snippet{}, err
	}
	host, found := placedOn(placed, input.Instance)
	if !found {
		return Snippet{}, &Refusal{
			Reason:   ReasonNativeInstanceNotPlaced,
			Role:     role.Role,
			Instance: input.Instance,
			Key:      input.Key,
			Layer:    LayerNative,
		}
	}

	snippet := Snippet{
		SnippetID:       newSnippetID(),
		Cluster:         input.Cluster,
		Definition:      loaded.ID,
		DefinitionMajor: loaded.SchemaVersion,
		Role:            role.Role,
		Instance:        input.Instance,
		Host:            host.Host,
		Key:             input.Key,
		Layer:           LayerNative,
		Value:           input.Value,
		ValueDigest:     digestOf(input.Value),
		Actor:           input.Actor,
		RecordedAt:      s.now().UTC(),
		hostID:          host.HostID,
	}
	if err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := deleteSnippet(ctx, tx, s.engine, snippet); err != nil {
			return err
		}
		insert := store.Bind(s.engine, `INSERT INTO configuration_native_snippet (snippet_id, cluster_name, definition_id, definition_major, role, instance, host_id, snippet_key, layer, snippet_value, value_digest, actor, recorded_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, insert,
			snippet.SnippetID, snippet.Cluster, snippet.Definition, snippet.DefinitionMajor, snippet.Role,
			snippet.Instance, snippet.hostID, snippet.Key, snippet.Layer, snippet.Value, snippet.ValueDigest, snippet.Actor, snippet.RecordedAt,
		); err != nil {
			return fmt.Errorf("configuration: cannot record the native snippet: %w", err)
		}
		return audit.Append(ctx, tx, s.engine, s.snippetEvent(snippet, input.Effective, "absent", "native", false))
	}); err != nil {
		return Snippet{}, err
	}
	return snippet, nil
}

func (s *Service) RemoveSnippet(ctx context.Context, key SnippetKey) (Snippet, error) {
	snippet, err := s.snippetOf(ctx, key)
	if err != nil {
		return Snippet{}, err
	}
	if err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := deleteSnippet(ctx, tx, s.engine, snippet); err != nil {
			return err
		}
		return audit.Append(ctx, tx, s.engine, s.snippetEvent(snippet, key.Effective, "native", "absent", true))
	}); err != nil {
		return Snippet{}, err
	}
	return snippet, nil
}

func (s *Service) Snippets(ctx context.Context, cluster string, definitionID string, role string) (SnippetList, error) {
	query := store.Bind(s.engine, snippetColumns+` WHERE n.cluster_name = ? AND n.definition_id = ? AND n.role = ? ORDER BY n.instance, n.snippet_key`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, definitionID, role)
	if err != nil {
		return SnippetList{}, fmt.Errorf("configuration: cannot read the native snippets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	snippets := SnippetList{Snippets: make([]Snippet, 0)}
	for rows.Next() {
		snippet, err := scanSnippet(rows)
		if err != nil {
			return SnippetList{}, err
		}
		snippets.Snippets = append(snippets.Snippets, snippet)
	}
	if err := rows.Err(); err != nil {
		return SnippetList{}, fmt.Errorf("configuration: cannot read the native snippets: %w", err)
	}
	return snippets, nil
}

func (s *Service) nativeValues(ctx context.Context, cluster string, definitionID string, major int, role string) (map[string]map[string]string, error) {
	query := store.Bind(s.engine, `SELECT instance, snippet_key, snippet_value FROM configuration_native_snippet
WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ?`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, definitionID, major, role)
	if err != nil {
		return nil, fmt.Errorf("configuration: cannot read the native snippets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	values := map[string]map[string]string{}
	for rows.Next() {
		var instance, key, value string
		if err := rows.Scan(&instance, &key, &value); err != nil {
			return nil, fmt.Errorf("configuration: cannot read a native snippet: %w", err)
		}
		if values[instance] == nil {
			values[instance] = map[string]string{}
		}
		values[instance][key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("configuration: cannot read the native snippets: %w", err)
	}
	return values, nil
}

func (s *Service) snippetOf(ctx context.Context, key SnippetKey) (Snippet, error) {
	query := store.Bind(s.engine, snippetColumns+` WHERE n.cluster_name = ? AND n.definition_id = ? AND n.role = ? AND n.instance = ? AND n.snippet_key = ?`)
	snippet, err := scanSnippet(s.db.SQL().QueryRowContext(ctx, query, key.Cluster, key.Definition, key.Role, key.Instance, key.Key))
	if errors.Is(err, sql.ErrNoRows) {
		return Snippet{}, &Refusal{Reason: ReasonSnippetNotFound, Role: key.Role, Instance: key.Instance, Key: key.Key, Layer: LayerNative}
	}
	if err != nil {
		return Snippet{}, err
	}
	return snippet, nil
}

func scanSnippet(row rowScanner) (Snippet, error) {
	var snippet Snippet
	if err := row.Scan(
		&snippet.SnippetID, &snippet.Cluster, &snippet.Definition, &snippet.DefinitionMajor, &snippet.Role,
		&snippet.Instance, &snippet.hostID, &snippet.Host, &snippet.Key, &snippet.Layer, &snippet.Value,
		&snippet.ValueDigest, &snippet.Actor, &snippet.RecordedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Snippet{}, err
		}
		return Snippet{}, fmt.Errorf("configuration: cannot read a native snippet: %w", err)
	}
	snippet.RecordedAt = snippet.RecordedAt.UTC()
	return snippet, nil
}

func deleteSnippet(ctx context.Context, tx *sql.Tx, engine store.Engine, snippet Snippet) error {
	remove := store.Bind(engine, `DELETE FROM configuration_native_snippet WHERE cluster_name = ? AND definition_id = ? AND definition_major = ? AND role = ? AND host_id = ? AND instance = ? AND snippet_key = ?`)
	if _, err := tx.ExecContext(ctx, remove, snippet.Cluster, snippet.Definition, snippet.DefinitionMajor, snippet.Role, snippet.hostID, snippet.Instance, snippet.Key); err != nil {
		return fmt.Errorf("configuration: cannot remove the native snippet: %w", err)
	}
	return nil
}

func (s *Service) snippetEvent(snippet Snippet, effective string, previous string, next string, removed bool) audit.Event {
	epoch := int64(0)
	if s.epoch != nil {
		epoch = s.epoch.Value()
	}
	return audit.Event{
		Actor:           snippet.Actor,
		Effective:       effective,
		Scope:           snippet.Cluster,
		Action:          actionSnippet,
		ObjectType:      objectSnippet,
		ObjectID:        snippet.SnippetID,
		PrevState:       previous,
		NewState:        next,
		ControllerEpoch: epoch,
		Detail: map[string]any{
			"removed":          removed,
			"definition":       snippet.Definition,
			"definition_major": snippet.DefinitionMajor,
			"role":             snippet.Role,
			"instance":         snippet.Instance,
			"key":              snippet.Key,
			"layer":            LayerNative,
			"value_digest":     snippet.ValueDigest,
		},
	}
}

func (s *Service) roleContext(ctx context.Context, definitionID string, roleName string) (definition.Definition, definition.Role, Templates, error) {
	if strings.TrimSpace(definitionID) == "" || strings.TrimSpace(roleName) == "" {
		return definition.Definition{}, definition.Role{}, nil, &Refusal{Reason: ReasonUnknownRole, Role: roleName}
	}
	loaded, err := s.definitions.Select(definition.Identity{ID: definitionID, Major: definition.SupportedMajor})
	if err != nil {
		return definition.Definition{}, definition.Role{}, nil, refusalOf(err)
	}
	role, declared := loaded.Role(roleName)
	if !declared {
		return definition.Definition{}, definition.Role{}, nil, &Refusal{Reason: ReasonUnknownRole, Role: roleName}
	}
	templates, err := LoadTemplates(s.definitionRoot, role)
	if err != nil {
		return definition.Definition{}, definition.Role{}, nil, err
	}
	return loaded, role, templates, nil
}

func placedOn(instances []Instance, instance string) (Instance, bool) {
	for _, placed := range instances {
		if placed.Instance == instance {
			return placed, true
		}
	}
	return Instance{}, false
}

func newSnippetID() string {
	return snippetPrefix + "-" + newID()
}
