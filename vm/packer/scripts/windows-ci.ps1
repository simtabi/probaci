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
winget install --id Git.Git --exact --silent --accept-package-agreements --accept-source-agreements
New-ItemProperty -Path 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -Value 'C:\Program Files\Git\bin\sh.exe' -PropertyType String -Force | Out-Null
