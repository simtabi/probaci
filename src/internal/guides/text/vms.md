# Virtual machines

VM jobs cover what containers cannot: Windows, macOS (xcodebuild, iOS), and Linux kernel features.

## How a VM job runs

1. Reset to the configured clean snapshot.
2. Start the VM.
3. Copy the run snapshot in over SSH as a tarball, run the job with `sh -c` (Git for Windows' `sh` on Windows guests), copy `$LOCAL_CI_OUT` back.
4. Stop the VM.

| Provider | Reset | Start | Stop | List |
|---|---|---|---|---|
| Parallels (`prlctl`) | `snapshot-switch <vm> --id <id>` | `start` | `stop --kill` | `list --all --json` |
| VMware (`vmrun -T fusion\|ws`) | `revertToSnapshot <vmx> <name>` | `start <vmx> nogui` | `stop <vmx> hard` | `list` |
| Vagrant | `snapshot restore <machine> <name>` | `up` | `halt --force` | `global-status --machine-readable` |

`prlctl` addresses snapshots by ID; set `snapshot:` to the `{id}` from `prlctl snapshot-list <vm>` (a name is looked up in `--tree` output, which is not a stable format). VMware without `ssh:` uses `vmrun getGuestIPAddress -wait` and connects as `ci@<ip>`. These argv shapes are pinned by unit tests with a fake CLI; they could not be run against real hypervisors in the environment this was built in (Parallels' CLI could not initialise inside the build sandbox, and VMware, Vagrant and Packer were not installed).

```sh
local-ci vm list
local-ci vm reset win11 && local-ci vm start win11 && local-ci vm stop win11
```

## Building slim images with Packer

Templates in `vm/packer/` (plugins `github.com/hashicorp/parallels` ~> 1.2.8 and `github.com/vmware/vmware` ~> 2.1.7):

| Template | Builders | Host |
|---|---|---|
| `ubuntu-minimal` | `parallels-iso`, `vmware-iso` | any (ARM64 ISO by default) |
| `debian-netinst` | `parallels-iso`, `vmware-iso` | any |
| `windows11-arm` | `parallels-iso` | Apple Silicon |
| `windows-server-core` | `vmware-iso` | x86-64 only (no ARM64 Server ISO) |
| `macos` | `parallels-ipsw` | Apple Silicon |

```sh
export PKR_VAR_build_password="$(openssl rand -base64 24)"
export PKR_VAR_password_hash="$(openssl passwd -6 "$PKR_VAR_build_password")"
export PKR_VAR_ci_public_key="$(cat ~/.ssh/local-ci.pub)"
export PKR_VAR_iso_checksum="sha256:<from the distribution's SHA256SUMS>"
local-ci vm build ubuntu-minimal --only parallels-iso.linux
```

Provisioning installs only git, curl, tar and OpenSSH, adds the public key, locks the password and clears caches. Size guests for a laptop (2 CPUs, 4 GB, 20 GB disk for Linux). Take the clean snapshot after the build and name it in `.local-ci.yml`.

The Linux templates render their installer files with Packer's `templatefile()`. The Windows `autounattend.xml` still carries a `REPLACED_AT_BUILD` placeholder password that you must substitute before building, and the macOS template's `parallels-ipsw` fields follow the plugin docs but have not been validated: run `packer validate` first. Xcode needs an Apple ID, so install it by hand once and snapshot after.

## Incus and Docker engine VMs

A VMPal Linux VM can also serve as a remote Incus and Docker engine. `local-ci vm incus setup` finds the best one, installs what it lacks and checks SSH and the Docker context; see [Incus engine VMs](tools/incus.md).

## Licensing

- **Windows:** an unactivated Windows 11 guest works for CI with a watermark and limited personalisation; Windows Server evaluation media runs 180 days. Use licences your organisation owns beyond that.
- **macOS:** Apple's licence allows up to two additional macOS instances per Apple-branded computer, for development and testing. macOS guests therefore belong on Mac hosts only; `doctor` warns when one is configured.
- **Tools:** Packer core is BUSL-1.1; the Parallels (MPL-2.0) and VMware (MPL-2.0, maintained by Broadcom) plugins are open source. Vagrant releases up to 2.4.9 are BUSL-1.1 (its `main` branch returned to MIT on 2026-11-02, unreleased); vagrant-parallels is MIT and vagrant-vmware-desktop is free (MPL-2.0). `prlctl` automation needs Parallels Desktop Pro or Business; VMware's builders need Fusion Pro 13.6+ or Workstation Pro 17.6+. local-ci only invokes these tools; it never vendors them.

---

[← Docs index](../README.md#documentation)
