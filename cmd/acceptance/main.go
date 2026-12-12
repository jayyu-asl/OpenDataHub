package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/acceptance"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const stage = acceptance.GuestStaging

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("acceptance", flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "print the version and exit")
	hostName := flags.String("host", "", "the acceptance guest's DNS name or address")
	port := flags.Int("port", 0, "the guest's SSH port, 22 when unset")
	user := flags.String("user", "", "the acceptance account the route connects as")
	fingerprint := flags.String("fingerprint", "", "the inventory's pinned host key fingerprint")
	keyPath := flags.String("key", "", "the acceptance account's private key")
	floor := flags.String("floor", "", "the floor the plan declares: el8 or el9")
	plan := flags.String("plan", "host-contract", "the plan to run")
	attestations := flags.String("attestations", "", "the directory the run writes its attestation and record to")
	leases := flags.String("leases", "", "the directory that holds the guest leases")
	driver := flags.String("driver", "odh-acceptance", "the identity of the driver that ran the plan")
	manifestPath := flags.String("role-manifest", "contracts/roles/starter-set.json", "the role manifest the host contract emits its lists from")
	schemaPath := flags.String("role-schema", "contracts/roles/role-manifest.schema.json", "the role manifest's schema")
	distributionPath := flags.String("distribution", "contracts/distribution/distribution-manifest.json", "the pinned distribution manifest")
	distributionShape := flags.String("distribution-schema", "contracts/distribution/distribution-manifest.schema.json", "the distribution manifest's schema")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: acceptance --host <name> --user <account> --key <path> --fingerprint <SHA256:...> --floor <el8|el9> --attestations <dir> --leases <dir>")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(os.Stdout, version.Line("acceptance"))
		return 0
	}

	if *hostName == "" || *user == "" || *keyPath == "" || *fingerprint == "" || *floor == "" || *attestations == "" || *leases == "" {
		flags.Usage()
		return 2
	}
	declared := acceptance.Floor(*floor)
	if declared != acceptance.FloorEL8 && declared != acceptance.FloorEL9 {
		fmt.Fprintf(os.Stderr, "acceptance: -floor = %q, want el8 or el9\n", *floor)
		return 2
	}
	if *plan != "host-contract" {
		fmt.Fprintf(os.Stderr, "acceptance: -plan = %q, and the host-contract plan is the one this command carries\n", *plan)
		return 2
	}

	signer, err := readKey(*keyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acceptance: %v\n", err)
		return 2
	}
	host, err := hostContractPlan(*manifestPath, *schemaPath, *distributionPath, *distributionShape, declared)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acceptance: %v\n", err)
		return 2
	}

	sequence, err := nextSequence(*attestations, *driver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acceptance: %v\n", err)
		return 2
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	target := &acceptance.Guest{
		Target: sshroute.Target{DNSName: *hostName, Port: *port, User: *user, Fingerprint: *fingerprint, Signer: signer},
		Dial:   acceptance.SSH(),
	}
	defer func() { _ = target.Close() }()

	runner := &acceptance.Runner{
		Plan:      host,
		Host:      target,
		Identity:  acceptance.Identity{Date: time.Now().UTC(), Sequence: sequence, Driver: *driver},
		Substrate: "the acceptance guest " + *hostName + " over the verified SSH route",
		Artifact:  version.Line("odh"),
		NotProven: "nothing beyond the plan's declared end state: the plan proves the host contract's install, observe and recover steps on the guest it addressed, and it executes no acceptance case of docs/r1/acceptance/cases.md, so it derives no ledger row and every one of those cases stays an unexecuted gap",
		Directory: *attestations,
		Lease:     acceptance.NewLease(*leases, *hostName),
	}

	outcome, err := runner.Run(ctx)
	if target.Err() != nil && err == nil {
		err = target.Err()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "acceptance: %v\n", err)
	}
	if outcome.Location != "" {
		fmt.Fprintf(os.Stdout, "attestation %s\n", outcome.Location)
		fmt.Fprintf(os.Stdout, "run %s on the %s floor at the %s tier\n", outcome.Record.RunIdentity, outcome.Attestation.Floor, outcome.Attestation.Tier)
		fmt.Fprintf(os.Stdout, "artifact and runtime: %s\n", outcome.Attestation.ArtifactAndRuntime)
		for _, held := range outcome.Record.Cases {
			fmt.Fprintf(os.Stdout, "case %s: %s\n", held.Case, held.ActualResult)
		}
	}
	if err != nil {
		return 1
	}
	return 0
}

func readKey(path string) (ssh.Signer, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the acceptance account's key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(body)
	if err != nil {
		return nil, fmt.Errorf("cannot read the acceptance account's key %s: %w", path, err)
	}
	return signer, nil
}

func nextSequence(directory string, driver string) (int, error) {
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return 1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("cannot read the attestation directory: %w", err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	sequence := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".attestation.json") || !strings.HasPrefix(name, today+"-") {
			continue
		}
		fields := strings.Split(strings.TrimSuffix(name, ".attestation.json"), "-")
		if len(fields) < 5 || strings.Join(fields[4:], "-") != driver {
			continue
		}
		held, err := strconv.Atoi(fields[3])
		if err != nil {
			continue
		}
		if held > sequence {
			sequence = held
		}
	}
	return sequence + 1, nil
}

func hostContractPlan(manifestPath string, schemaPath string, distributionPath string, distributionShape string, floor acceptance.Floor) (acceptance.Plan, error) {
	manifest, err := rolemanifest.Load(manifestPath, schemaPath)
	if err != nil {
		return acceptance.Plan{}, fmt.Errorf("cannot load the role manifest: %w", err)
	}
	pinned, err := distribution.Load(distributionPath, distributionShape)
	if err != nil {
		return acceptance.Plan{}, fmt.Errorf("cannot load the distribution manifest: %w", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		return acceptance.Plan{}, fmt.Errorf("cannot emit the shared lists: %w", err)
	}
	lists := []privilege.List{}
	paths := []acceptance.PathState{}
	for _, key := range []string{rolemanifest.Manager, rolemanifest.Agent} {
		list, declared := emitted.List(key)
		if !declared {
			return acceptance.Plan{}, fmt.Errorf("the emitted lists carry no %s's list", key)
		}
		lists = append(lists, list)
		paths = append(paths, acceptance.PathState{Path: "/etc/sudoers.d/" + list.Account, Owner: "root", Group: "root", Mode: "440"})
	}

	install := func(ctx context.Context, target acceptance.HostTarget) error {
		for _, list := range lists {
			target.InstallFile(list.Account, "/etc/sudoers.d/"+list.Account, []byte(list.Sudoers), "0440")
		}
		result, err := target.Exec(ctx, "root", nil, []string{"visudo", "-c"})
		if err != nil {
			return err
		}
		if result.ExitCode != 0 {
			return fmt.Errorf("visudo refused the emitted lists: %s%s", result.Stdout, result.Stderr)
		}
		return nil
	}
	observe := func(ctx context.Context, target acceptance.HostTarget) error {
		for _, list := range lists {
			result, err := target.Exec(ctx, "root", nil, []string{"cat", "/etc/sudoers.d/" + list.Account})
			if err != nil {
				return err
			}
			if result.ExitCode != 0 {
				return fmt.Errorf("the list of %s is not installed: %s", list.Account, strings.TrimSpace(result.Stderr))
			}
			if strings.TrimSpace(result.Stdout) != strings.TrimSpace(list.Sudoers) {
				return fmt.Errorf("the installed list of %s is not the emitted list", list.Account)
			}
		}
		return nil
	}
	recover := func(ctx context.Context, target acceptance.HostTarget) error {
		result, err := target.Exec(ctx, "root", nil, []string{"stat", "-c", "%n", stage})
		if err != nil {
			return err
		}
		if result.ExitCode == 0 {
			return fmt.Errorf("the staging directory of a killed run %s is still present after the reclaim", stage)
		}
		return nil
	}

	return acceptance.Plan{
		ID:    "host-contract",
		Floor: floor,
		Cases: []acceptance.Case{
			{ID: "HOST-LISTS", Phase: acceptance.PhaseInstall, Requirements: []string{"ODH-OPS-004", "ODH-OPS-006"}, Creates: []string{stage}, Run: install},
			{ID: "HOST-FACTS", Phase: acceptance.PhaseObserve, Requirements: []string{"ODH-OPS-004"}, Run: observe},
			{
				ID:      "HOST-ACCEPTANCE-CASES",
				Phase:   acceptance.PhaseObserve,
				Scope:   "mandatory",
				GapNote: "estate: the acceptance cases of docs/r1/acceptance/cases.md need the acceptance environment provider's guests and are executed by the runbook of each case, not by this plan",
			},
			{
				ID:      "HOST-UPGRADE",
				Phase:   acceptance.PhaseUpgrade,
				GapNote: "estate: upgrading an acceptance guest is a runbook action of the acceptance environment provider and is not automated here",
			},
			{ID: "HOST-RECLAIM", Phase: acceptance.PhaseRecover, Run: recover},
		},
		EndState: acceptance.EndState{Paths: paths},
	}, nil
}
