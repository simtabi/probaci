# Windows 11 on ARM guest (Apple Silicon hosts). Build:
#   local-ci vm build windows11-arm --only parallels-iso.win
# Microsoft distributes Windows 11 ARM64 ISOs from its download page; set iso_url
# and iso_checksum to the file you downloaded. Activation: an unactivated guest
# works for CI but shows a watermark and limits personalisation; use a licence
# your organisation owns (docs/vms.md). VMware Fusion runs Windows 11 ARM too:
# add a vmware-iso source with guest_os_type "arm-windows11-64" if you use Fusion.
packer {
  required_plugins {
    parallels = { source = "github.com/hashicorp/parallels", version = "~> 1.2.8" }
  }
}

variable "iso_url"        { type = string }
variable "iso_checksum"   { type = string }
variable "ci_public_key"  { type = string }
variable "build_password" {
  type      = string
  sensitive = true
}

source "parallels-iso" "win" {
  guest_os_type          = "win-11"
  iso_url                = var.iso_url
  iso_checksum           = var.iso_checksum
  cpus                   = 4
  memory                 = 8192
  disk_size              = 65536
  floppy_files           = ["autounattend.xml", "../scripts/windows-ci.ps1"]
  communicator           = "ssh"
  ssh_username           = "ci"
  ssh_password           = var.build_password
  ssh_timeout            = "2h"
  parallels_tools_flavor = "win-arm"
  shutdown_command       = "shutdown /s /t 10 /f"
  vm_name                = "local-ci-windows11-arm"
}

build {
  sources = ["source.parallels-iso.win"]
  provisioner "powershell" {
    environment_vars = ["CI_PUBLIC_KEY=${var.ci_public_key}"]
    script           = "../scripts/windows-ci.ps1"
  }
}
