# Run as an administrator in a Windows VM by `probaci runners image build` and
# `probaci runners vm prepare`. It can be run again: what is there in the right version stays.
# This file is ASCII, because Windows PowerShell 5 reads any other wrongly.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$languages = '@LANGUAGES@'
$root = 'C:\probaci'
$machine = 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment'

function stopWith($why) {
  [Console]::Error.WriteLine($why)
  exit 1
}
function tell($what) { [Console]::Error.WriteLine($what) }

# Of Windows itself: what this program runs as can be another.
switch ((Get-ItemProperty $machine).PROCESSOR_ARCHITECTURE) {
  'ARM64' { $arch = 'arm64' }
  'AMD64' { $arch = 'x64' }
  default { stopWith "there is no runner for $_" }
}

# Windows keeps scripts from running, also those a workflow is made of, and paths short.
# It calls it an error that this script itself runs under another policy, so what counts
# is what is set afterwards.
try { Set-ExecutionPolicy -Scope LocalMachine -ExecutionPolicy RemoteSigned -Force } catch { }
if ((Get-ExecutionPolicy -Scope LocalMachine) -ne 'RemoteSigned') { stopWith 'the VM does not let scripts run' }
Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem' LongPathsEnabled 1 -Type DWord

# An update of Windows would begin in every clone anew.
$update = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU'
New-Item $update -Force | Out-Null
Set-ItemProperty $update NoAutoUpdate 1 -Type DWord

foreach ($folder in '', '\bin', '\runners', '\languages', '\tools', '\downloads') { New-Item -ItemType Directory -Force "$root$folder" | Out-Null }
$contents = "$root\contents"
$had = @()
if (Test-Path $contents) { $had = @(Get-Content $contents) }
$have = New-Object System.Collections.Generic.List[string]
$have.Add("processor - $arch")

# onPath puts a folder before all others, for this script and for what runs later.
function onPath($folder) {
  $now = (Get-ItemProperty $machine).Path -split ';' | Where-Object { $_ -and $_ -ne $folder }
  [Environment]::SetEnvironmentVariable('Path', (@($folder) + $now) -join ';', 'Machine')
  $env:Path = "$folder;$env:Path"
}
onPath "$root\bin"

# works FOLDER COMMAND VERSION: does it say that version within two minutes?
$said = "$root\downloads\said"
function works($folder, $says, $version) {
  if (-not (Test-Path $folder)) { return $false }
  $line = $says.Replace('/', '\')
  $p = Start-Process cmd.exe -ArgumentList "/d /c $line >`"$said`" 2>&1 <nul" -WorkingDirectory $folder -WindowStyle Hidden -PassThru
  if (-not $p.WaitForExit(120000)) { taskkill.exe /t /f /pid $p.Id | Out-Null }
  return ((Get-Content $said -Raw -ErrorAction SilentlyContinue) + '').Contains($version)
}

# run a program of Windows and stop when it fails.
function run($program) {
  & $program @args
  if ($LASTEXITCODE -ne 0) { stopWith "$program ended with $LASTEXITCODE" }
}

function add($kind, $id, $version, $take, $says, $from, $sum) {
  $file = "$root\downloads\$id"
  if ($take -ne '') { $file += '.zip' } else { $file += '.exe' }
  $own = $true # it has a folder for itself
  switch ("$kind,$take") {
    { $_ -like 'runner,*' } { $to = "$root\runners\$id"; break }
    { $_ -like 'language,*' } { $to = "$root\languages\$id"; break }
    'tool,.' { $to = "$root\tools\$id"; break }
    default { $to = "$root\bin"; $own = $false }
  }
  if ($had -cnotcontains "$kind $id $version" -or -not (works $to $says $version)) {
    tell "downloading $id $version"
    run curl.exe -fsSL --retry 5 --retry-all-errors --connect-timeout 30 -o $file $from
    if ((Get-FileHash -Algorithm SHA256 $file).Hash -ne $sum) { stopWith "${id}: the file that was downloaded is not the one its makers published" }
    if ($own -and (Test-Path $to)) { Remove-Item -Recurse -Force $to }
    New-Item -ItemType Directory -Force $to | Out-Null
    if ($id -eq 'git') {
      $p = Start-Process $file -ArgumentList '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /NOCANCEL' -Wait -PassThru
      if ($p.ExitCode -ne 0) { stopWith "Git's installer ended with $($p.ExitCode)" }
    } elseif ($take -eq '') {
      Copy-Item -Force $file "$to\$id.exe"
    } elseif ($kind -eq 'language') {
      run tar.exe -xf $file -C $to --strip-components=1
      if ($id -eq 'node') {
        # What npm installs for everyone has to be on the PATH too.
        New-Item -ItemType Directory -Force "$root\npm" | Out-Null
        Set-Content -Encoding ascii "$to\node_modules\npm\npmrc" "prefix=$root\npm"
      }
    } elseif ($take -eq '.') {
      run tar.exe -xf $file -C $to
    } else {
      run tar.exe -xf $file -C $to "$take.exe"
    }
    Remove-Item -Force $file # its space is needed before the next one comes
  }
  # The folders that hold Git's bash, npm's programs and Go's have to be found.
  if ($id -eq 'git') { onPath 'C:\Program Files\Git\bin' }
  if ($id -eq 'node') { onPath "$root\npm" }
  if ($own -and $kind -ne 'runner') {
    if (Test-Path "$to\bin") { onPath "$to\bin" } else { onPath $to }
  }
  if (-not (works $to $says $version)) { stopWith "$id $version does not start: $(Get-Content $said -Tail 1 -ErrorAction SilentlyContinue)" }
  $have.Add("$kind $id $version")
}
  # @ITEMS@

# Scripts run in the newer PowerShell too.
run "$root\tools\pwsh\pwsh.exe" -NoProfile -NonInteractive -Command 'try { Set-ExecutionPolicy -Scope LocalMachine -ExecutionPolicy RemoteSigned -Force } catch { }; exit [int]((Get-ExecutionPolicy -Scope LocalMachine) -ne ''RemoteSigned'')'

# Runners that were not chosen this time, and languages when none were.
foreach ($there in Get-ChildItem -Directory "$root\runners") {
  if (-not ($have -like "runner $($there.Name) *")) { Remove-Item -Recurse -Force $there.FullName }
}
if ($languages -eq '') { Remove-Item -Recurse -Force "$root\languages\*" }

# The VM holds no registration and nothing of a job.
foreach ($left in '.runner', '.credentials', '.credentials_rsaparams', '_work') {
  Remove-Item -Recurse -Force "$root\runners\*\$left" -ErrorAction SilentlyContinue
}
Remove-Item -Recurse -Force "$root\downloads"
Remove-Item -Force 'C:\Users\Public\probaci-prepare.ps1' -ErrorAction SilentlyContinue
Set-Content -Encoding ascii $contents $have

# Jobs run as the VM's account, which is not elevated and has to write beside the runners.
run icacls.exe $root /grant '*S-1-5-32-545:(OI)(CI)M' /T /C /Q | Out-Null
$have | ForEach-Object { "probaci has $_" }
