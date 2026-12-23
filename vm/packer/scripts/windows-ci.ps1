# Provision a Windows CI guest for local-ci: OpenSSH server (key auth only),
# Git for Windows (its sh runs local-ci job scripts) and nothing else.
$ErrorActionPreference = 'Stop'
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
Set-Service -Name sshd -StartupType Automatic
Start-Service sshd
$keys = 'C:\ProgramData\ssh\administrators_authorized_keys'
Set-Content -Path $keys -Value $env:CI_PUBLIC_KEY
icacls $keys /inheritance:r /grant 'Administrators:F' /grant 'SYSTEM:F' | Out-Null
(Get-Content C:\ProgramData\ssh\sshd_config) -replace '^#?PasswordAuthentication .*', 'PasswordAuthentication no' | Set-Content C:\ProgramData\ssh\sshd_config
# From its own release, checked: Server Core has no winget. Resolved 2026-12-23.
$release = 'https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2'
if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') {
  $file, $sum = 'Git-2.56.1.2-arm64.exe', '5ff5bb442ad5cfead030b4a3e490dc7e7d74b83f3a6b1ed85c8e66529c36cbff'
} else {
  $file, $sum = 'Git-2.56.1.2-64-bit.exe', '4666c08263a3d9e2b2631cc27a4b4b4fac67ce9815470b8fe10219dc09bd8b1f'
}
$setup = Join-Path $env:TEMP $file
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$ProgressPreference = 'SilentlyContinue'
Invoke-WebRequest -UseBasicParsing "$release/$file" -OutFile $setup
if ((Get-FileHash $setup -Algorithm SHA256).Hash -ne $sum) { throw "$file does not have the checksum it should have" }
$done = Start-Process $setup -ArgumentList '/VERYSILENT', '/NORESTART', '/SP-', '/SUPPRESSMSGBOXES' -Wait -PassThru
if ($done.ExitCode -ne 0) { throw "Git's installer ended with $($done.ExitCode)" }
Remove-Item $setup
New-ItemProperty -Path 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -Value 'C:\Program Files\Git\bin\sh.exe' -PropertyType String -Force | Out-Null
