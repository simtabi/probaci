# Windows Server Core guest, x86-64 only: Microsoft ships no ARM64 Server ISO, so
# this builds on Intel/AMD hosts (VMware Workstation on Windows/Linux, or an Intel
# Mac). Build:  local-ci vm build windows-server-core --only vmware-iso.win
# The evaluation ISO runs 180 days unactivated; use a licence you own beyond that.
packer {
  required_plugins {
    vmware = { source = "github.com/vmware/vmware", version = "~> 2.1.7" }
  }
}

variable "iso_url"        { type = string }
variable "iso_checksum"   { type = string }
variable "ci_public_key"  { type = string }
variable "build_password" {
  type      = string
  sensitive = true
}

source "vmware-iso" "win" {
  guest_os_type          = "windows2022srvnext-64"
  headless               = true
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
  shutdown_command       = "shutdown /s /t 10 /f"
  vm_name                = "local-ci-windows-server-core"
}

build {
  sources = ["source.vmware-iso.win"]
  provisioner "powershell" {
    environment_vars = ["CI_PUBLIC_KEY=${var.ci_public_key}"]
    script           = "../scripts/windows-ci.ps1"
  }
}
