package coverage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	ReasonUndeclaredRole      = "undeclared_role"
	ReasonNoListEntry         = "no_list_entry"
	ReasonRoleNotCovered      = "role_not_covered"
	ReasonActuatorNotDeclared = "actuator_not_declared"

	objectPrivilegeCoverage = "privilege_coverage"
)

var (
	ErrNoDatabase = errors.New("coverage: the management database is not open")
	controlVerbs  = []string{"start", "stop", "restart"}
	actuatorVerbs = []string{"start", "stop"}
)

type Intended struct {
	Role     string
	Instance string
	Hosts    []string
}

type Placement struct {
	Role      string   `json:"role"`
	Instance  string   `json:"instance"`
	Unit      string   `json:"unit"`
	Principal string   `json:"principal"`
	Account   string   `json:"account"`
	Hosts     []string `json:"hosts"`
	Entries   []string `json:"entries"`
}

type Gap struct {
	Role      string   `json:"role"`
	Instance  string   `json:"instance"`
	Unit      string   `json:"unit"`
	Principal string   `json:"principal"`
	Account   string   `json:"account"`
	Hosts     []string `json:"hosts"`
	Reason    string   `json:"reason"`
	Entry     string   `json:"entry"`
}

type ListSummary struct {
	Principal string `json:"principal"`
	Account   string `json:"account"`
	Entries   int    `json:"entries"`
}

type Report struct {
	Placements []Placement   `json:"placements"`
	Uncovered  []Gap         `json:"uncovered"`
	Lists      []ListSummary `json:"lists"`
}

type Options struct {
	DB       *store.DB
	Manifest rolemanifest.Manifest
	Emitted  privilege.Emitted
}

type Service struct {
	db       *store.DB
	engine   store.Engine
	manifest rolemanifest.Manifest
	emitted  privilege.Emitted
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	return &Service{db: opts.DB, engine: opts.DB.Engine(), manifest: opts.Manifest, emitted: opts.Emitted}, nil
}

func Check(manifest rolemanifest.Manifest, emitted privilege.Emitted, intended []Intended) Report {
	report := Report{Placements: []Placement{}, Uncovered: []Gap{}, Lists: []ListSummary{}}
	for _, list := range emitted.Lists {
		report.Lists = append(report.Lists, ListSummary{
			Principal: list.Principal,
			Account:   list.Account,
			Entries:   len(list.Entries),
		})
	}

	for _, item := range intended {
		placement, declared := IntendedPlacement(manifest, item)
		if !declared {
			report.Uncovered = append(report.Uncovered, Gap{
				Role:     item.Role,
				Instance: item.Instance,
				Hosts:    HostsOf(item),
				Reason:   ReasonUndeclaredRole,
			})
			continue
		}

		admitted := listOf(emitted, placement.Principal)
		placement.Entries = RequiredEntries(manifest, placement)
		gaps := []Gap{}
		for _, required := range placement.Entries {
			if admits(admitted, required) {
				continue
			}
			gaps = append(gaps, Gap{
				Role:      placement.Role,
				Instance:  placement.Instance,
				Unit:      placement.Unit,
				Principal: placement.Principal,
				Account:   placement.Account,
				Hosts:     HostsOf(item),
				Reason:    ReasonNoListEntry,
				Entry:     required,
			})
		}
		report.Uncovered = append(report.Uncovered, gaps...)
		if len(gaps) == 0 {
			report.Placements = append(report.Placements, placement)
		}
	}
	return report
}

func Actuators(manifest rolemanifest.Manifest, emitted privilege.Emitted) []Gap {
	gaps := []Gap{}
	admitted := listOf(emitted, privilege.PrincipalB)
	declared := make(map[string]bool, len(manifest.NativeActions))

	for _, action := range manifest.NativeActions {
		for _, instance := range action.Instances {
			unit := action.ActuatorUnitName(instance)
			declared[unit] = true
			for _, verb := range actuatorVerbs {
				required := entry.Systemctl(verb, unit).Text()
				if admits(admitted, required) {
					continue
				}
				gaps = append(gaps, Gap{
					Role:      action.Role,
					Instance:  instance,
					Unit:      unit,
					Principal: privilege.PrincipalB,
					Account:   manifest.Principals[privilege.PrincipalB].Account,
					Hosts:     []string{},
					Reason:    ReasonNoListEntry,
					Entry:     required,
				})
			}
		}
	}

	for _, unit := range emitted.Units {
		if declared[unit.Unit] {
			continue
		}
		gaps = append(gaps, Gap{
			Unit:      unit.Unit,
			Principal: privilege.PrincipalB,
			Account:   unit.Account,
			Hosts:     []string{},
			Reason:    ReasonActuatorNotDeclared,
		})
	}
	return gaps
}

func Deployment(manifest rolemanifest.Manifest, emitted privilege.Emitted) []Gap {
	gaps := []Gap{}
	consider := func(role, instance, unit, authority string) {
		principal := privilege.PrincipalB
		if authority == rolemanifest.AuthorityManagement {
			principal = privilege.PrincipalA
		}
		account := manifest.Principals[principal].Account
		admitted := listOf(emitted, principal)
		placement := Placement{Role: role, Instance: instance, Unit: unit, Principal: principal, Account: account}
		for _, required := range RequiredEntries(manifest, placement) {
			if admits(admitted, required) {
				continue
			}
			gaps = append(gaps, Gap{
				Role:      role,
				Instance:  instance,
				Unit:      unit,
				Principal: principal,
				Account:   account,
				Hosts:     []string{},
				Reason:    ReasonNoListEntry,
				Entry:     required,
			})
		}
	}

	for _, instance := range manifest.RoleInstances() {
		consider(instance.Role, instance.Instance, instance.Unit, instance.Authority)
	}
	for _, pattern := range manifest.RoleInstancePatterns() {
		consider(pattern.Role, rolemanifest.WildcardInstance, pattern.Unit, pattern.Authority)
	}
	return gaps
}

func PrincipalAEntries(unit string) []string {
	required := make([]string, 0, len(controlVerbs))
	for _, verb := range controlVerbs {
		required = append(required, entry.Systemctl(verb, unit).Text())
	}
	return required
}

func PrincipalBEntries(manifest rolemanifest.Manifest, role, instance, unit string) []string {
	required := PrincipalAEntries(unit)
	for _, action := range manifest.NativeActions {
		if action.Role != role {
			continue
		}
		for _, candidate := range action.Instances {
			if candidate != instance {
				continue
			}
			actuator := action.ActuatorUnitName(instance)
			for _, verb := range actuatorVerbs {
				required = append(required, entry.Systemctl(verb, actuator).Text())
			}
		}
	}
	return required
}

func RequiredEntries(manifest rolemanifest.Manifest, placement Placement) []string {
	if placement.Principal != privilege.PrincipalB {
		return PrincipalAEntries(placement.Unit)
	}
	return PrincipalBEntries(manifest, placement.Role, placement.Instance, placement.Unit)
}

func IntendedPlacement(manifest rolemanifest.Manifest, intended Intended) (Placement, bool) {
	declared, found := manifest.RoleInstance(intended.Role, intended.Instance)
	if !found {
		return Placement{}, false
	}
	return placementOf(manifest, intended, declared.Unit, declared.Authority), true
}

func placementOf(manifest rolemanifest.Manifest, intended Intended, unit, authority string) Placement {
	principal := privilege.PrincipalB
	if authority == rolemanifest.AuthorityManagement {
		principal = privilege.PrincipalA
	}
	return Placement{
		Role:      intended.Role,
		Instance:  intended.Instance,
		Unit:      unit,
		Principal: principal,
		Account:   manifest.Principals[principal].Account,
		Hosts:     HostsOf(intended),
	}
}

func HostsOf(intended Intended) []string {
	if intended.Hosts == nil {
		return []string{}
	}
	return intended.Hosts
}

func listOf(emitted privilege.Emitted, principal string) []privilege.Entry {
	for _, list := range emitted.Lists {
		if list.Principal == principal {
			return list.Entries
		}
	}
	return nil
}

func admits(entries []privilege.Entry, required string) bool {
	for _, item := range entries {
		if matches(item.Text(), required) {
			return true
		}
	}
	return false
}

func matches(pattern, text string) bool {
	return sudoers.Match(pattern, text)
}

func (s *Service) Report(ctx context.Context, scope string) (Report, error) {
	intended, err := s.intended(ctx, scope)
	if err != nil {
		return Report{}, err
	}
	return Check(s.manifest, s.emitted, intended), nil
}

func (s *Service) Refuse(ctx context.Context, scope string) error {
	report, err := s.Report(ctx, scope)
	if err != nil {
		return err
	}
	if len(report.Uncovered) == 0 {
		return nil
	}
	gap := report.Uncovered[0]
	return api.Deny(api.CodeConflict, map[string]string{
		"reason":   ReasonRoleNotCovered,
		"role":     gap.Role,
		"instance": gap.Instance,
	})
}

func (s *Service) intended(ctx context.Context, scope string) ([]Intended, error) {
	if scope == "" {
		return nil, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "scope"})
	}

	query := "SELECT h.dns_name, r.role, r.instance FROM host_intended_role r JOIN host h ON h.host_id = r.host_id"
	arguments := []any{}
	if scope != api.ManagerScope {
		query += " WHERE h.cluster_name = ?"
		arguments = append(arguments, scope)
	}
	query += " ORDER BY r.role, r.instance, h.dns_name"

	rows, err := s.db.SQL().QueryContext(ctx, store.Bind(s.engine, query), arguments...)
	if err != nil {
		return nil, fmt.Errorf("coverage: cannot read the intended roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	intended := make([]Intended, 0)
	for rows.Next() {
		var dnsName, role, instance string
		if err := rows.Scan(&dnsName, &role, &instance); err != nil {
			return nil, fmt.Errorf("coverage: cannot read an intended role: %w", err)
		}
		if len(intended) > 0 {
			last := &intended[len(intended)-1]
			if last.Role == role && last.Instance == instance {
				last.Hosts = append(last.Hosts, dnsName)
				continue
			}
		}
		intended = append(intended, Intended{Role: role, Instance: instance, Hosts: []string{dnsName}})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("coverage: cannot read the intended roles: %w", err)
	}
	return intended, nil
}
