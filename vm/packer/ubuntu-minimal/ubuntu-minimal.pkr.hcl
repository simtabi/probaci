# Slim Linux CI guest for local-ci VM jobs: OpenSSH, git, curl and a "ci" user,
# nothing else. Build:  local-ci vm build ubuntu-minimal --only parallels-iso.linux
#                   or  local-ci vm build ubuntu-minimal --only vmware-iso.linux
# The ISO URL and checksum are variables: set the current point release and its
# SHA-256 from the distribution's own SHA256SUMS. Then snapshot the VM as "clean".
packer {
  required_plugins {
    parallels = { source = "github.com/hashicorp/parallels", version = "~> 1.2.8" }
    vmware    = { source = "github.com/vmware/vmware", version = "~> 2.1.7" }
  }
}

variable "iso_url"      { default = "https://cdimage.ubuntu.com/releases/24.04/release/ubuntu-24.04.3-live-server-arm64.iso" }
variable "iso_checksum" { type = string } # "sha256:<hex>" from the distribution's SHA256SUMS
variable "ci_public_key" {
  type        = string
  description = "SSH public key local-ci connects with (the private key stays on the host)"
}
variable "build_password" {
  type      = string
  sensitive = true
  # Used only during the build and locked by the provisioner; pass it with
  # PKR_VAR_build_password from a generator, never a literal.
}
variable "password_hash" {
  type      = string
  sensitive = true
  # crypt(3) SHA-512 of build_password: openssl passwd -6 "$PKR_VAR_build_password"
}
variable "cpus"   { default = 2 }
variable "memory" { default = 4096 }
variable "disk"   { default = 20480 }

locals { shutdown = "echo '${var.build_password}' | sudo -S shutdown -P now" }

source "parallels-iso" "linux" {
  guest_os_type          = "ubuntu"
  iso_url                = var.iso_url
  iso_checksum           = var.iso_checksum
  http_content           = { "/user-data" = templatefile("http/user-data.pkrtpl", { password_hash = var.password_hash, ci_public_key = var.ci_public_key }), "/meta-data" = "" }
  boot_wait              = "5s"
  boot_command           = ["c<wait>", "linux /casper/vmlinuz --- autoinstall ds=\"nocloud-net;seedfrom=http://{{ .HTTPIP }}:{{ .HTTPPort }}/\"<enter><wait>", "initrd /casper/initrd<enter><wait>", "boot<enter>"]
  cpus                   = var.cpus
  memory                 = var.memory
  disk_size              = var.disk
  ssh_username           = "ci"
  ssh_password           = var.build_password
  ssh_timeout            = "45m"
  parallels_tools_flavor = "lin-arm"
  shutdown_command       = local.shutdown
  vm_name                = "local-ci-ubuntu-minimal"
}

source "vmware-iso" "linux" {
  guest_os_type    = "arm-ubuntu-64"
  iso_url          = var.iso_url
  iso_checksum     = var.iso_checksum
  http_content     = { "/user-data" = templatefile("http/user-data.pkrtpl", { password_hash = var.password_hash, ci_public_key = var.ci_public_key }), "/meta-data" = "" }
  boot_wait        = "5s"
  boot_command     = ["c<wait>", "linux /casper/vmlinuz --- autoinstall ds=\"nocloud-net;seedfrom=http://{{ .HTTPIP }}:{{ .HTTPPort }}/\"<enter><wait>", "initrd /casper/initrd<enter><wait>", "boot<enter>"]
  cpus             = var.cpus
  memory           = var.memory
  disk_size        = var.disk
  headless         = true
  ssh_username     = "ci"
  ssh_password     = var.build_password
  ssh_timeout      = "45m"
  shutdown_command = local.shutdown
  vm_name          = "local-ci-ubuntu-minimal"
}

build {
  sources = ["source.parallels-iso.linux", "source.vmware-iso.linux"]
  provisioner "shell" {
    execute_command  = "echo '${var.build_password}' | sudo -S env {{ .Vars }} sh '{{ .Path }}'"
    environment_vars = ["CI_PUBLIC_KEY=${var.ci_public_key}"]
    script           = "../scripts/linux-ci.sh"
  }
}
