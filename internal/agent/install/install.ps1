<#
.SYNOPSIS
  Installs the Avalok agent as a Windows service.

.DESCRIPTION
  Run in an elevated PowerShell:

    & ([scriptblock]::Create((irm {{SERVER_URL}}/agent/install.ps1))) -Token <TOKEN>

  or download the script and run: .\install.ps1 -Token <TOKEN>
  Parameters can also come from the environment: AVALOK_TOKEN, AVALOK_SERVER.

  Re-running the script is safe: it upgrades the binary, updates the given settings in
  C:\ProgramData\Avalok\agent.yaml (keeping your edits) and restarts the service.

  AVALOK_AGENT_DOWNLOAD_URL overrides the base URL holding the release zip and checksums.txt
  (default https://github.com/avalokhq/avalok/releases/download/v<VERSION>).
#>
[CmdletBinding()]
param(
    # Enrollment token from Fleet > Agents (needed unless already enrolled).
    [string]$Token = $env:AVALOK_TOKEN,
    # Avalok URL.
    [string]$Server = "{{SERVER_URL}}",
    # Agent name shown in Avalok (default: computer name).
    [string]$Name = "",
    # Labels, k=v,k2=v2.
    [string]$Labels = "",
    # Comma-separated file globs the agent may read.
    [string]$AllowFiles = "",
    # Agent version (default: the server's version, or the latest release).
    [string]$Version = "{{VERSION}}",
    # Remove the service and binary.
    [switch]$Uninstall,
    # With -Uninstall: also delete configuration and identity.
    [switch]$Purge
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest is very slow with the progress bar

$Repo = 'https://github.com/avalokhq/avalok'
$InstallDir = Join-Path $env:ProgramFiles 'Avalok'
$Bin = Join-Path $InstallDir 'avalok-agent.exe'
$DataDir = Join-Path $env:ProgramData 'Avalok'
$Conf = Join-Path $DataDir 'agent.yaml'
$StateDir = Join-Path $DataDir 'state'
$ServiceName = 'avalok-agent'

function Say([string]$m) { Write-Host "avalok: $m" }
function Fail([string]$m) { Write-Host "avalok: error: $m" -ForegroundColor Red; exit 1 }

function ProxyHint {
    if ($env:HTTPS_PROXY) { return "The download used the proxy $($env:HTTPS_PROXY); check that it allows github.com." }
    return 'If this host needs a proxy, set $env:HTTPS_PROXY = "http://proxy:3128" and run the installer again.'
}

# Placeholders that were not filled in by the server count as unset.
if ($Server -like '*{{*') { $Server = $env:AVALOK_SERVER }
if (-not $Server) { $Server = '' }
if ($Version -like '*{{*' -or $Version -eq 'dev') { $Version = '' }
$Version = $Version.TrimStart('v')

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Fail 'run this installer from an elevated PowerShell (Run as administrator).'
}

# ---- uninstall ----
if ($Uninstall) {
    if (Test-Path $Bin) {
        $uargs = @("uninstall", "--config", $Conf)
        if ($Purge) { $uargs += "--purge" }
        & $Bin @uargs
        if ($LASTEXITCODE -ne 0) { Write-Warning 'service removal reported an error' }
    } elseif (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        Stop-Service -Name $ServiceName -Force -ErrorAction SilentlyContinue
        & sc.exe delete $ServiceName | Out-Null
    }
    Remove-Item -Recurse -Force $InstallDir -ErrorAction SilentlyContinue
    if ($Purge) {
        Remove-Item -Recurse -Force $DataDir -ErrorAction SilentlyContinue
        Say 'avalok-agent removed, including its configuration and identity'
    } else {
        Say "avalok-agent removed (configuration kept in $DataDir; use -Purge to delete it)"
    }
    exit 0
}

# ---- platform ----
$arch = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
if ($arch -ne 'AMD64') { Fail "unsupported architecture $arch (only amd64 builds are published for Windows)" }

# Older Windows PowerShell defaults to TLS 1.0.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$proxyArgs = @{}
if ($env:HTTPS_PROXY) { $proxyArgs['Proxy'] = $env:HTTPS_PROXY }

if (-not $Version) {
    try {
        $rel = Invoke-RestMethod -UseBasicParsing @proxyArgs -Uri 'https://api.github.com/repos/avalokhq/avalok/releases/latest'
        $Version = ([string]$rel.tag_name).TrimStart('v')
    } catch {
        Fail "could not find the latest release: $($_.Exception.Message). $(ProxyHint) Or pass -Version X.Y.Z."
    }
}

# ---- download and verify ----
$asset = "avalok-agent_${Version}_windows_amd64.zip"
$base = $env:AVALOK_AGENT_DOWNLOAD_URL
if (-not $base) { $base = "$Repo/releases/download/v$Version" }
$base = $base.TrimEnd('/')

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("avalok-agent-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Say "downloading avalok-agent $Version"
    $zip = Join-Path $tmp $asset
    $sums = Join-Path $tmp 'checksums.txt'
    try {
        Invoke-WebRequest -UseBasicParsing @proxyArgs -Uri "$base/$asset" -OutFile $zip
        Invoke-WebRequest -UseBasicParsing @proxyArgs -Uri "$base/checksums.txt" -OutFile $sums
    } catch {
        Fail "could not download $base/${asset}: $($_.Exception.Message). $(ProxyHint)"
    }

    $want = $null
    foreach ($line in Get-Content $sums) {
        $parts = $line -split '\s+', 2
        if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $asset) { $want = $parts[0].ToLowerInvariant(); break }
    }
    if (-not $want) { Fail "$asset is not listed in checksums.txt" }
    $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
    if ($want -ne $got) { Fail "checksum mismatch for $asset (expected $want, got $got): the download is corrupt or was tampered with" }

    $unz = Join-Path $tmp 'x'
    Expand-Archive -Path $zip -DestinationPath $unz -Force
    $exe = Get-ChildItem -Path $unz -Recurse -Filter 'avalok-agent.exe' | Select-Object -First 1
    if (-not $exe) { Fail "avalok-agent.exe not found in $asset" }

    # Stop the running service so the binary can be replaced.
    $svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($svc -and $svc.Status -ne 'Stopped') {
        Stop-Service -Name $ServiceName -Force
        $svc.WaitForStatus('Stopped', (New-TimeSpan -Seconds 30))
    }
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    Copy-Item -Force -Path $exe.FullName -Destination $Bin
    Say "installed $Bin"
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}

# ---- data directory: only SYSTEM and Administrators may read the identity ----
New-Item -ItemType Directory -Force -Path $StateDir | Out-Null
& icacls.exe $DataDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Warning "could not restrict permissions on $DataDir" }

# ---- config, service, enrollment ----
$installArgs = @('install', '--config', $Conf, '--no-start')
if ($Server) { $installArgs += @('--server', $Server) }
if ($Name) { $installArgs += @('--name', $Name) }
if ($Labels) { $installArgs += @('--labels', $Labels) }
if ($AllowFiles) { $installArgs += @('--allow-files', $AllowFiles) }
# The service does not inherit the installer's environment; store the proxy in the config.
if ($env:HTTPS_PROXY) { $installArgs += @("--proxy", $env:HTTPS_PROXY) }
& $Bin @installArgs
if ($LASTEXITCODE -ne 0) { Fail 'avalok-agent install failed' }

if ($Token) {
    & $Bin enroll --config $Conf --token $Token
    if ($LASTEXITCODE -ne 0) {
        Fail "enrollment failed. Check the token (tokens expire; create a new one under Fleet > Agents) and that this host can reach the server. $(ProxyHint)"
    }
} else {
    & $Bin status --config $Conf --quiet | Out-Null
    if ($LASTEXITCODE -ne 0) { Fail 'this agent is not enrolled yet: re-run with -Token <TOKEN> (Fleet > Agents > Add agent)' }
}

Start-Service -Name $ServiceName
Write-Host ''
& $Bin status --config $Conf --wait 15s
Write-Host ''
Say "done. Logs: $DataDir\logs\agent.log   Config: $Conf (restart the 'Avalok Agent' service after editing)"
