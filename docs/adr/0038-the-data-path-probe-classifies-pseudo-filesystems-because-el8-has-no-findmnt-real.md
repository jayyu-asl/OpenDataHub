# The data-path probe classifies pseudo filesystems itself, because an EL8 host's findmnt has no --real

- Status: accepted
- Date: 2026-12-12

The role-preparation probe listed mounts with `findmnt --real` and asked for one path's mount with `findmnt --real --target <path>`. The flag exists on EL9 and not on EL8: util-linux 2.32.1, the newest package the EL8 line ships, answers `findmnt: unrecognized option '--real'` and exits 1, and it has no `--pseudo` either, so there is no CLI toggle to substitute. Every EL8 host therefore refused role-data-path proposals and every role preparation that reads a mount with `command_failed` — the ADR-0016 tier the suite runs on containers found it the first time the self-checks ran on the EL8 floor, which is exactly what the floor matrix exists to catch.

The platform now filters in its own code. The three probes run `findmnt --list -n -o TARGET,SOURCE,FSTYPE` and `findmnt --list -n -o TARGET,FSTYPE --target <path>`; `--list` keeps the shape `--real` used to imply, and a filesystem is refused as a data path when its FSTYPE is one libmount itself marks pseudo. The declared set reproduces `mnt_fstype_is_pseudofs` from util-linux 2.37 — `anon_inodefs`, `apparmorfs`, `autofs`, `bdev`, `binder`, `binfmt_misc`, `bpf`, `cgroup`, `cgroup2`, `configfs`, `cpuset`, `debugfs`, `devfs`, `devpts`, `devtmpfs`, `dlmfs`, `dmabuf`, `drm`, `efivarfs`, `fuse` and the named `fuse.*` entries that report no source, `fusectl`, `hugetlbfs`, `ipathfs`, `mqueue`, `nfsd`, `none`, `nsfs`, `overlay`, `pipefs`, `proc`, `pstore`, `ramfs`, `resctrl`, `rootfs`, `rpc_pipefs`, `securityfs`, `selinuxfs`, `smackfs`, `sockfs`, `spufs`, `sysfs`, `tmpfs`, `tracefs`, `vboxsf`, `virtiofs`. The EL8 list is a strict subset of that one, so the declaration is the union of both floors and a result does not change with the floor it was produced on.

Network filesystems stay real: `nfs`, `nfs4`, `cifs`, `smb3`, `9p`, `fuse.sshfs` and `fuse.curlftpfs` are not in the pseudo set, and classification never looks at a device major — `nfs` has major 0 and is a filesystem a data path can lie on.

The outcomes do not move. A pseudo filesystem under `--target` is refused with `data_path_absent` exactly as an empty `--real` answer was, and the preparation gate keeps `data_path_absent` for the path and `mount_absent` for a confirmed mount point that the listing no longer carries, with the same refusal kinds, observed state and stop.

Decided on [Container substrate: an explicit floor, one base layer per floor, and no residue](https://github.com/jayyu-asl/OpenDataHub/issues/172).

## Considered options

1. **Keep `--real` and require a newer util-linux on the EL8 floor.** Rejected: util-linux is a base operating-system package, an EL8 host admitted by the product carries 2.32, and a platform that needs a newer one would have to replace a vendor package on the customer's host.
2. **Drop the flag and offer every mount.** Rejected: `proc`, `sysfs`, `tmpfs` and the container's `overlay` root would become data-path candidates, which is a weaker product, not a portable one.
3. **Filter by major device number.** Rejected: `nfs` and other network filesystems report major 0, so the rule would refuse the very mounts a data disk is most likely to be.
4. **Ask `findmnt -t` with an exclusion list per floor.** Rejected: the list would have to be maintained twice and would change with a package update on either floor, while the classifier is one declaration the platform owns.
5. **Probe the mount table through `/proc/self/mounts`.** Rejected: it carries no filesystem classification either, and the `findmnt` answer is already the interface the host contract names as an unprivileged probe.

## Consequences

- An EL8 host answers the role-data-path proposal and the role-preparation mount gate again, with the refusals the EL9 floor proves.
- The pseudo-filesystem set is a platform declaration, not a query: a filesystem added to a future util-linux is refused only when this list is extended, and the list is what the unit test classifies.
- `findmnt` is asked for two columns instead of one, so a refused path is distinguishable from a path that no mount contains only by the FSTYPE the probe reads.
- The seam tests' `findmnt` fixture answers the new argument vector; no claim they make changes.
