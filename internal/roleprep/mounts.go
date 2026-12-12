package roleprep

import (
	"context"
	"strconv"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

const SystemDiskRisk = "the candidate lies on the system disk: role data would share the root filesystem with the operating system, which the host contract forbids without an explicit operator decision"

type Mount struct {
	Target      string `json:"target"`
	Source      string `json:"source"`
	FSType      string `json:"fs_type"`
	AvailableKB int64  `json:"available_kb"`
	SystemDisk  bool   `json:"system_disk"`
}

type Candidate struct {
	Path        string `json:"path"`
	MountPoint  string `json:"mount_point"`
	Source      string `json:"source"`
	FSType      string `json:"fs_type"`
	AvailableKB int64  `json:"available_kb"`
	SystemDisk  bool   `json:"system_disk"`
	Risk        string `json:"risk"`
}

type Proposal struct {
	Role           string      `json:"role"`
	Instance       string      `json:"instance"`
	RoleInstanceID string      `json:"role_instance_id"`
	Candidates     []Candidate `json:"candidates"`
	Confirmed      *DataPath   `json:"confirmed" jsonschema:"nullable"`
}

type ProposalReport struct {
	Host      string     `json:"host"`
	Mounts    []Mount    `json:"mounts"`
	Proposals []Proposal `json:"proposals"`
}

var pseudoFilesystems = map[string]struct{}{
	"anon_inodefs": {}, "apparmorfs": {}, "autofs": {}, "bdev": {}, "binder": {}, "binfmt_misc": {}, "bpf": {},
	"cgroup": {}, "cgroup2": {}, "configfs": {}, "cpuset": {}, "debugfs": {}, "devfs": {}, "devpts": {},
	"devtmpfs": {}, "dlmfs": {}, "dmabuf": {}, "drm": {}, "efivarfs": {}, "fuse": {}, "fusectl": {},
	"hugetlbfs": {}, "ipathfs": {}, "mqueue": {}, "nfsd": {}, "none": {}, "nsfs": {}, "overlay": {},
	"pipefs": {}, "proc": {}, "pstore": {}, "ramfs": {}, "resctrl": {}, "rootfs": {}, "rpc_pipefs": {},
	"securityfs": {}, "selinuxfs": {}, "smackfs": {}, "sockfs": {}, "spufs": {}, "sysfs": {}, "tmpfs": {},
	"tracefs": {}, "vboxsf": {}, "virtiofs": {},
	"fuse.archivemount": {}, "fuse.avfsd": {}, "fuse.dumpfs": {}, "fuse.encfs": {},
	"fuse.gvfs-fuse-daemon": {}, "fuse.gvfsd-fuse": {}, "fuse.lxcfs": {}, "fuse.rofiles-fuse": {},
	"fuse.vmware-vmblock": {}, "fuse.xwmfs": {},
}

func pseudoFilesystem(fstype string) bool {
	_, pseudo := pseudoFilesystems[fstype]
	return pseudo
}

func mountPointOf(result sshroute.Result) (string, bool) {
	fields := strings.Fields(result.Stdout)
	if result.ExitCode != 0 || len(fields) == 0 {
		return "", false
	}
	if len(fields) > 1 && pseudoFilesystem(fields[len(fields)-1]) {
		return "", false
	}
	return fields[0], true
}

func (r *runner) mounts(ctx context.Context) ([]Mount, *steprun.Result) {
	listing, err := r.Run(ctx, []string{findmntPath, "--list", "-n", "-o", "TARGET,SOURCE,FSTYPE"}, nil)
	if err != nil || listing.ExitCode != 0 {
		return nil, &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonCommandFailed,
			Stop:        true,
		}
	}

	capacity, err := r.Run(ctx, []string{dfPath, "-P", "-k"}, nil)
	if err != nil || capacity.ExitCode != 0 {
		return nil, &steprun.Result{
			Outcome:     effect.OutcomeFailed,
			RefusalKind: effect.RefusalCommandFailed,
			Reason:      ReasonCommandFailed,
			Stop:        true,
		}
	}

	available := availableByTarget(capacity.Stdout)
	mounts := make([]Mount, 0, 8)
	for _, line := range strings.Split(listing.Stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		target := fields[0]
		source := fields[1]
		fstype := ""
		if len(fields) > 2 {
			fstype = fields[2]
		}
		if pseudoFilesystem(fstype) {
			continue
		}
		mounts = append(mounts, Mount{
			Target:      target,
			Source:      source,
			FSType:      fstype,
			AvailableKB: available[target],
			SystemDisk:  target == "/",
		})
	}
	return mounts, nil
}

func availableByTarget(output string) map[string]int64 {
	available := map[string]int64{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "Filesystem" {
			continue
		}
		value, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			continue
		}
		available[strings.Join(fields[5:], " ")] = value
	}
	return available
}

func candidatePath(mount Mount, placement Placement) string {
	if mount.Target == "/" {
		return "/odh/" + placement.ID
	}
	return strings.TrimSuffix(mount.Target, "/") + "/odh/" + placement.ID
}

func proposalsFor(placements []Placement, mounts []Mount, confirmed []DataPath) []Proposal {
	proposals := make([]Proposal, 0, len(placements))
	for _, placement := range placements {
		candidates := make([]Candidate, 0, len(mounts))
		for _, mount := range mounts {
			candidate := Candidate{
				Path:        candidatePath(mount, placement),
				MountPoint:  mount.Target,
				Source:      mount.Source,
				FSType:      mount.FSType,
				AvailableKB: mount.AvailableKB,
				SystemDisk:  mount.SystemDisk,
			}
			if mount.SystemDisk {
				candidate.Risk = SystemDiskRisk
			}
			candidates = append(candidates, candidate)
		}
		proposal := Proposal{
			Role:           placement.Role,
			Instance:       placement.Instance,
			RoleInstanceID: placement.ID,
			Candidates:     candidates,
		}
		for _, choice := range confirmed {
			if choice.Role == placement.Role && choice.Instance == placement.Instance {
				recorded := choice
				proposal.Confirmed = &recorded
				break
			}
		}
		proposals = append(proposals, proposal)
	}
	return proposals
}
