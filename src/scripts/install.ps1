<#
.SYNOPSIS
  Install probaci on Windows, from GitHub only.
.DESCRIPTION
  The download is checked against the release's checksums.txt; without a match nothing
  is installed. It goes to %LOCALAPPDATA%\Programs\probaci, which is added to your PATH.
  While there is no release, or with -Source, probaci is built here from the main branch,
  with the Go that is there or one from go.dev, which is checked against the checksum
  go.dev names and removed again.
.EXAMPLE
  .\install.ps1
.EXAMPLE
  .\install.ps1 -Source
.EXAMPLE
  .\install.ps1 -Version v0.1.0 -InstallDir D:\tools
#>
#Requires -Version 5
[CmdletBinding()]
param(
  [string]$Version,
  [switch]$Source,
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

if (-not $Version -and -not $Source) {
  try {
    $Version = (Invoke-RestMethod -Headers @{ Accept = 'application/vnd.github+json' } "https://api.github.com/repos/$repo/releases/latest").tag_name
  } catch {
    if (Test-Gh) { $Version = gh release view --repo $repo --json tagName --jq .tagName }
  }
  if (-not $Version) {
    Write-Host 'there is no release yet, so probaci is built here from its source'
    $Source = $true
  }
}
if (-not $Source) {
  if ($Version -notlike 'v*') { $Version = "v$Version" }
  if ($Version -notmatch '^v[A-Za-z0-9.-]+$') { throw "$Version is not a version" }
}

# Build-Source builds the main branch in $work and returns the program.
function Build-Source {
  Write-Host 'downloading the source'
  Invoke-WebRequest -UseBasicParsing "https://codeload.github.com/$repo/zip/refs/heads/main" -OutFile (Join-Path $work 'src.zip')
  Expand-Archive (Join-Path $work 'src.zip') (Join-Path $work 'src')
  $module = Join-Path (Get-ChildItem (Join-Path $work 'src') -Directory | Select-Object -First 1).FullName 'src'
  $env:GOFLAGS = '-modcacherw' # so that the folder can be removed again
  $env:CGO_ENABLED = '0'
  $env:GOTOOLCHAIN = 'auto'
  $go = (Get-Command go -ErrorAction SilentlyContinue).Source
  if (-not $go) {
    $file = (Invoke-RestMethod 'https://go.dev/dl/?mode=json')[0].files |
      Where-Object { $_.os -eq 'windows' -and $_.arch -eq $arch -and $_.kind -eq 'archive' } | Select-Object -First 1
    if (-not $file) { throw "go.dev has no Go for Windows on $arch; install Go, then run this again" }
    Write-Host "downloading $($file.filename), for this build only"
    $zip = Join-Path $work 'go.zip'
    Invoke-WebRequest -UseBasicParsing "https://go.dev/dl/$($file.filename)" -OutFile $zip
    if ((Get-FileHash $zip -Algorithm SHA256).Hash -ne $file.sha256) { throw "$($file.filename) does not have the checksum go.dev names; nothing was installed" }
    Expand-Archive $zip $work
    $go = Join-Path $work 'go\bin\go.exe'
    $env:GOPATH = Join-Path $work 'gopath'
    $env:GOCACHE = Join-Path $work 'cache'
  }
  $out = Join-Path $work 'probaci.exe'
  Push-Location $module
  try {
    & $go build -trimpath -ldflags "-s -w -X github.com/$repo/src/internal/version.Version=0.0.0-source" -o $out ./cmd/probaci | Out-Host
    if ($LASTEXITCODE -ne 0) { throw 'the build did not work; nothing was installed' }
  } finally {
    Pop-Location
  }
  return $out
}

$asset = "probaci_windows_$arch.exe"
$work = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
$before = $env:GOFLAGS, $env:CGO_ENABLED, $env:GOTOOLCHAIN, $env:GOPATH, $env:GOCACHE
New-Item -ItemType Directory -Path $work | Out-Null
try {
  if ($Source) {
    $exe = Build-Source
  } else {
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
  }

  # For this session, so that probaci runs at once and install finds its folder there.
  if (($env:Path -split ';') -notcontains $InstallDir) { $env:Path = "$InstallDir;$env:Path" }
  & $exe install --dir $InstallDir
  if ($LASTEXITCODE -ne 0) { throw "could not install to $InstallDir" }
} finally {
  $env:GOFLAGS, $env:CGO_ENABLED, $env:GOTOOLCHAIN, $env:GOPATH, $env:GOCACHE = $before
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
Write-Host 'next: cd to a project and run: probaci setup'
