package roleprep

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
	"github.com/jayyu-asl/OpenDataHub/internal/steprun"
)

type mountAnswers map[string]sshroute.Result

func (m mountAnswers) Run(_ context.Context, argv []string, _ []byte) (sshroute.Result, error) {
	return m[strings.Join(argv, " ")], nil
}

func (m mountAnswers) Close() error {
	return nil
}

func mountRunner(answers mountAnswers, dataPaths ...DataPath) *runner {
	return &runner{Runner: steprun.Runner{Route: answers}, dataPaths: dataPaths}
}

func TestThePlatformClassifiesTheFilesystemsLibmountCallsPseudo(t *testing.T) {
	real := []string{"ext4", "xfs", "btrfs", "zfs", "vfat", "iso9660", "squashfs", "ceph", "glusterfs", "nfs", "nfs4", "cifs", "smb3", "9p", "fuse.sshfs", "fuse.curlftpfs"}
	pseudo := []string{
		"anon_inodefs", "apparmorfs", "autofs", "bdev", "binder", "binfmt_misc", "bpf", "cgroup", "cgroup2",
		"configfs", "cpuset", "debugfs", "devfs", "devpts", "devtmpfs", "dlmfs", "dmabuf", "drm", "efivarfs",
		"fuse", "fuse.gvfsd-fuse", "fuse.lxcfs", "fusectl", "hugetlbfs", "ipathfs", "mqueue", "nfsd", "none",
		"nsfs", "overlay", "pipefs", "proc", "pstore", "ramfs", "resctrl", "rootfs", "rpc_pipefs", "securityfs",
		"selinuxfs", "smackfs", "sockfs", "spufs", "sysfs", "tmpfs", "tracefs", "vboxsf", "virtiofs",
	}
	for _, fstype := range real {
		if pseudoFilesystem(fstype) {
			t.Fatalf("%s is a filesystem a data path can lie on, and the probe calls it pseudo", fstype)
		}
	}
	for _, fstype := range pseudo {
		if !pseudoFilesystem(fstype) {
			t.Fatalf("%s is a pseudo filesystem, and the probe would offer it as a data path", fstype)
		}
	}
}

func TestTheMountListingCarriesOnlyTheFilesystemsADataPathCanUse(t *testing.T) {
	listing := "/usr/bin/findmnt --list -n -o TARGET,SOURCE,FSTYPE"
	capacity := "/usr/bin/df -P -k"
	r := mountRunner(mountAnswers{
		listing: {Stdout: "/ overlay overlay\n/proc proc proc\n/srv /dev/sda1 ext4\n/dev/shm tmpfs tmpfs\n/srv/zk1 /dev/sdb1 xfs\n"},
		capacity: {Stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n" +
			"overlay 100 1 99 1% /\n/dev/sda1 200 1 199 1% /srv\n/dev/sdb1 300 1 299 1% /srv/zk1\n"},
	})

	mounts, refusal := r.mounts(context.Background())
	if refusal != nil {
		t.Fatalf("read the mounts of the host: %+v", refusal)
	}
	if len(mounts) != 2 || mounts[0].Target != "/srv" || mounts[1].Target != "/srv/zk1" {
		t.Fatalf("mounts = %+v, want the real filesystems only", mounts)
	}
	if mounts[0].FSType != "ext4" || mounts[0].AvailableKB != 199 {
		t.Fatalf("the ext4 mount = %+v, want the fstype and the capacity df reported", mounts[0])
	}
}

func TestTheDataPathProbeReadsAndRefusesTheMountOfAPath(t *testing.T) {
	probe := "/usr/bin/findmnt --list -n -o TARGET,FSTYPE --target "

	if point, found := mountPointOf(sshroute.Result{Stdout: "/srv   xfs\n"}); !found || point != "/srv" {
		t.Fatalf("a path on xfs read as %q (found %v), want /srv", point, found)
	}
	if point, found := mountPointOf(sshroute.Result{Stdout: "/proc   proc\n"}); found {
		t.Fatalf("a path on a pseudo filesystem read as %q, want it refused", point)
	}
	if _, found := mountPointOf(sshroute.Result{Stdout: "", ExitCode: 1}); found {
		t.Fatal("a probe that found no mount was accepted")
	}

	placement := Placement{Role: "datanode", Instance: "dn7"}
	answers := func(target string) *runner {
		listing := "/usr/bin/findmnt --list -n -o TARGET,SOURCE,FSTYPE"
		capacity := "/usr/bin/df -P -k"
		return mountRunner(mountAnswers{
			listing:                {Stdout: "/srv /dev/sda1 ext4\n"},
			capacity:               {Stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 200 1 199 1% /srv\n"},
			probe + "/srv/odh/dn7": {Stdout: target},
		}, DataPath{Role: "datanode", Instance: "dn7", MountPoint: "/srv", Path: "/srv/odh/dn7"})
	}

	if refusal := answers("/srv   ext4").dataPathGate(context.Background(), placement); refusal != nil {
		t.Fatalf("the data path on the confirmed mount = %+v, want it admitted", refusal)
	}
	refusal := answers("/proc   proc").dataPathGate(context.Background(), placement)
	if refusal == nil || refusal.Reason != ReasonDataPathAbsent || refusal.RefusalKind != effect.RefusalWrongTargetState || !refusal.Stop {
		t.Fatalf("the data path on a pseudo filesystem = %+v, want %s", refusal, ReasonDataPathAbsent)
	}
}
