package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	StateNotRecorded = "not_recorded"

	NoCommandAttempted = "no command attempted"
	NoListMissing      = "no list entry is missing"
)

type Privilege struct {
	Files []InstalledFile `json:"files"`
	Lists []ListSummary   `json:"lists"`
	Hosts []HostPrivilege `json:"hosts"`
}

type InstalledFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type ListSummary struct {
	Principal string `json:"principal"`
	Account   string `json:"account"`
	Path      string `json:"path"`
	NotesPath string `json:"notes_path"`
	Entries   int    `json:"entries"`
}

type HostPrivilege struct {
	Host       string         `json:"host"`
	State      string         `json:"state"`
	Account    string         `json:"account"`
	Granted    int            `json:"granted"`
	Missing    []coverage.Gap `json:"missing"`
	Refusals   []Refusal      `json:"refusals"`
	RecordedAt *time.Time     `json:"recorded_at" jsonschema:"nullable"`
}

type Refusal struct {
	Ref         string `json:"ref"`
	Kind        string `json:"kind"`
	Operation   string `json:"operation"`
	Command     string `json:"command"`
	MissingList string `json:"missing_list"`
}

func (s *Service) privilegeSection(ctx context.Context, cluster string, hosts []inventory.Host) (Privilege, error) {
	section := Privilege{Files: s.installedFiles(), Lists: s.listSummaries(), Hosts: []HostPrivilege{}}
	for _, host := range hosts {
		record, err := s.hostPrivilege(ctx, cluster, host)
		if err != nil {
			return Privilege{}, err
		}
		section.Hosts = append(section.Hosts, record)
	}
	return section, nil
}

func (s *Service) installedFiles() []InstalledFile {
	files := make([]InstalledFile, 0, len(s.emitted.Lists)*2)
	for _, file := range s.emitted.Files() {
		if !strings.HasPrefix(file.Path, privilege.SudoersDirectory+"/") {
			continue
		}
		files = append(files, InstalledFile{Path: file.Path, Content: file.Content})
	}
	return files
}

func (s *Service) listSummaries() []ListSummary {
	summaries := make([]ListSummary, 0, len(s.emitted.Lists))
	for _, list := range s.emitted.Lists {
		summaries = append(summaries, ListSummary{
			Principal: list.Principal,
			Account:   list.Account,
			Path:      privilege.SudoersDirectory + "/" + list.Account,
			NotesPath: privilege.SudoersDirectory + "/" + list.Account + ".md",
			Entries:   len(list.Entries),
		})
	}
	return summaries
}

func (s *Service) hostPrivilege(ctx context.Context, cluster string, host inventory.Host) (HostPrivilege, error) {
	record := HostPrivilege{
		Host:     host.DNSName,
		State:    StateNotRecorded,
		Account:  s.manifest.Principals[privilege.PrincipalB].Account,
		Missing:  []coverage.Gap{},
		Refusals: []Refusal{},
	}

	if s.preflight != nil {
		report, err := s.preflight.Report(ctx, cluster, host.HostID)
		switch {
		case err == nil:
			record.State = report.State
			record.Granted = len(report.Granted)
			record.Missing = report.Missing
			moment := report.RecordedAt
			record.RecordedAt = &moment
		case notRecorded(err):
		default:
			return HostPrivilege{}, err
		}
	}

	refusals, err := s.refusals(ctx, cluster, host.DNSName)
	if err != nil {
		return HostPrivilege{}, err
	}
	record.Refusals = refusals
	return record, nil
}

func notRecorded(err error) bool {
	var denial *api.Denial
	if !errors.As(err, &denial) {
		return false
	}
	return denial.Code == api.CodeNotFound && denial.Params["reason"] == privilegepreflight.ReasonNotRecorded
}

func refusalOf(ref, kind, operation, command, missingList string) Refusal {
	record := Refusal{Ref: ref, Kind: kind, Operation: operation, Command: command, MissingList: missingList}
	if kind == effect.RefusalPolicyRefused && command == "" {
		record.Command = NoCommandAttempted
		record.MissingList = NoListMissing
	}
	return record
}

func (s *Service) refusals(ctx context.Context, cluster, host string) ([]Refusal, error) {
	query := store.Bind(s.engine, `SELECT t.target_ref, a.refusal_kind, a.refusal_operation, a.refusal_command, a.refusal_missing_list
FROM attempt a
JOIN target_intent t ON t.intent_id = a.intent_id
JOIN operation_step st ON st.step_id = t.step_id
JOIN operation o ON o.operation_id = st.operation_id
WHERE o.scope = ? AND t.host = ? AND a.refusal_kind <> ''
ORDER BY t.target_ref, a.fence`)
	rows, err := s.db.SQL().QueryContext(ctx, query, cluster, host)
	if err != nil {
		return nil, fmt.Errorf("handoff: cannot read the recorded refusals: %w", err)
	}
	defer func() { _ = rows.Close() }()

	refusals := make([]Refusal, 0)
	for rows.Next() {
		var record Refusal
		if err := rows.Scan(&record.Ref, &record.Kind, &record.Operation, &record.Command, &record.MissingList); err != nil {
			return nil, fmt.Errorf("handoff: cannot read a recorded refusal: %w", err)
		}
		refusals = append(refusals, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("handoff: cannot read the recorded refusals: %w", err)
	}
	return refusals, nil
}
