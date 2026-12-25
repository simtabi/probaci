<#
.SYNOPSIS
  Install a released probaci on Windows, from the GitHub release only.
.DESCRIPTION
  The download is checked against the release's checksums.txt; without a match nothing
  is installed. It goes to %LOCALAPPDATA%\Programs\probaci, which is added to your PATH.
  While the repository is private it needs the GitHub CLI (gh), signed in.
.EXAMPLE
  .\install.ps1
.EXAMPLE
  .\install.ps1 -Version v0.1.0 -InstallDir D:\tools
#>
#Requires -Version 5
[CmdletBinding()]
param(
  [string]$Version,
  [string]$InstallDir = $env:PROBACI_INSTALL_DIR
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # the bar makes the download many times slower
$repo = 'simtabi/probaci'

switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { $arch = 'amd64' }
  'ARM64' { $arch = 'arm64' }
  'x86' { $arch = '386' }
  default { throw "no download for $($env:PROCESSOR_ARCHITECTURE)" }
}
if (-not $InstallDir) { $InstallDir = Join-Path $env:LOCALAPPDATA 'Programs\probaci' }

function Test-Gh {
  if (-not (Get-Command gh -ErrorAction SilentlyContinue)) { return $false }
  $ErrorActionPreference = 'Continue' # in PowerShell 5 a line on stderr would end the script
  gh auth status *> $null
  return $LASTEXITCODE -eq 0
}

if (-not $Version) {
  try {
    $Version = (Invoke-RestMethod -Headers @{ Accept = 'application/vnd.github+json' } "https://api.github.com/repos/$repo/releases/latest").tag_name
  } catch {
    if (Test-Gh) { $Version = gh release view --repo $repo --json tagName --jq .tagName }
  }
  if (-not $Version) { throw 'no release found; if the repository is private, sign in with: gh auth login' }
}
if ($Version -notlike 'v*') { $Version = "v$Version" }
if ($Version -notmatch '^v[A-Za-z0-9.-]+$') { throw "$Version is not a version" }

$asset = "probaci_windows_$arch.exe"
$work = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
try {
  Write-Host "downloading $asset $Version"
  try {
    foreach ($f in 'checksums.txt', $asset) {
      Invoke-WebRequest -UseBasicParsing "https://github.com/$repo/releases/download/$Version/$f" -OutFile (Join-Path $work $f)
    }
  } catch {
    if (-not (Test-Gh)) { throw "could not download $Version; if the repository is private, sign in with: gh auth login" }
    gh release download $Version --repo $repo --pattern $asset --pattern checksums.txt --dir $work --clobber
    if ($LASTEXITCODE -ne 0) { throw "$Version has no $asset" }
  }

  $want = Get-Content (Join-Path $work 'checksums.txt') | ForEach-Object {
    $sum, $file = $_ -split '\s+\*?', 2
    if ($file -eq $asset) { $sum }
  } | Select-Object -First 1
  if (-not $want) { throw "checksums.txt does not name $asset; nothing was installed" }
  $exe = Join-Path $work $asset
  $got = (Get-FileHash $exe -Algorithm SHA256).Hash
  if ($got -ne $want) { throw "$asset has the checksum $got, not $want; nothing was installed" } # -ne ignores case

  # For this session, so that probaci runs at once and install finds its folder there.
  if (($env:Path -split ';') -notcontains $InstallDir) { $env:Path = "$InstallDir;$env:Path" }
  & $exe install --dir $InstallDir
  if ($LASTEXITCODE -ne 0) { throw "could not install to $InstallDir" }
} finally {
  Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}

# Read and written as it is stored, so that %USERPROFILE% and the like stay variables.
$key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
$path = $key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
if (($path -split ';') -notcontains $InstallDir) {
  $key.SetValue('Path', ((@($path, $InstallDir) | Where-Object { $_ }) -join ';'), 'ExpandString')
  [Environment]::SetEnvironmentVariable('PROBACI_PATH_CHANGED', $null, 'User') # tells running programs to read it again
  Write-Host "added $InstallDir to your PATH; open a new terminal to use it"
}
& (Join-Path $InstallDir 'probaci.exe') version
