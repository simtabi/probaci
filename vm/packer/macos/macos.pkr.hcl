# macOS guest on Apple Silicon with Parallels' IPSW builder, for xcodebuild and
# Swift/iOS jobs. Apple's licence permits up to two additional macOS instances per
# Apple-branded host for development and testing, so this template only builds
# on a Mac and local-ci's doctor warns when a macOS VM is configured.
#
# UNVERIFIED: the parallels-ipsw field names below follow the plugin's v1.2.8
# docs/builders/ipsw.mdx as read on 2026-11-04 but have not been run here; check
# them with `packer validate` before the first build. Xcode cannot be installed
# unattended without an Apple ID, so install it once by hand and snapshot after.
packer {
  required_plugins {
    parallels = { source = "github.com/hashicorp/parallels", version = "~> 1.2.8" }
  }
}

variable "ipsw_url"       { type = string } # an IPSW from Apple's software update catalogue
variable "ipsw_checksum"  { type = string }
variable "ci_public_key"  { type = string }
variable "build_password" {
  type      = string
  sensitive = true
}

source "parallels-ipsw" "macos" {
  ipsw_url         = var.ipsw_url
  ipsw_checksum    = var.ipsw_checksum
  cpus             = 4
  memory           = 8192
  disk_size        = 102400
  ssh_username     = "ci"
  ssh_password     = var.build_password
  ssh_timeout      = "2h"
  shutdown_command = "echo '${var.build_password}' | sudo -S shutdown -h now"
  vm_name          = "local-ci-macos"
}

build {
  sources = ["source.parallels-ipsw.macos"]
  provisioner "shell" {
    environment_vars = ["CI_PUBLIC_KEY=${var.ci_public_key}"]
    inline = [
      "mkdir -p ~/.ssh && chmod 700 ~/.ssh && printf '%s\\n' \"$CI_PUBLIC_KEY\" > ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys",
      "echo '${var.build_password}' | sudo -S systemsetup -setremotelogin on",
    ]
  }
}
