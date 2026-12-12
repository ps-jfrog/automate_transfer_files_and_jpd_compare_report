<#
.SYNOPSIS
  Installs the jfrog-transfer-automation binary on Windows (no Python needed).

.DESCRIPTION
  Online:   .\install.ps1 [-Version v1.0.0]
  Offline:  .\install.ps1 -FromFile .\jfrog-transfer-automation_v1.0.0_windows_amd64.zip [-Checksums .\checksums.txt]

  Download location layout (Artifactory generic-repo tree made by build-release.sh):
    $env:JTA_BASE_URL/<version>/<platform>/<archive>     platform = windows-amd64 | windows-arm64
    $env:JTA_BASE_URL/<version>/checksums.txt
    $env:JTA_BASE_URL/latest/VERSION
  Set $env:JTA_TOKEN to send "Authorization: Bearer <token>" with downloads.

  NOTE: this script has not been executed in the environment where it was written (no PowerShell
  available). Test it on a Windows machine before shipping a release.
#>
[CmdletBinding()]
param(
    [string]$Version = 'latest',
    [string]$FromFile = '',
    [string]$Checksums = '',
    [string]$Prefix = (Join-Path $env:LOCALAPPDATA 'jfrog-transfer-automation'),
    [switch]$SkipVerify
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Invoke-WebRequest is very slow with the progress bar on PS 5.1
try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12 } catch { }

# OPEN DECISION: the customer download location is not decided yet. Deliberate placeholder that
# fails loudly; set $env:JTA_BASE_URL (or edit this constant at release time).
$DefaultBaseUrl = 'https://CHANGE-ME.invalid/artifactory/CHANGE-ME-repo/jfrog-transfer-automation'
$BaseUrl = if ($env:JTA_BASE_URL) { $env:JTA_BASE_URL } else { $DefaultBaseUrl }
$Name = 'jfrog-transfer-automation'

function Get-Remote([string]$Url, [string]$Dest) {
    $headers = @{}
    if ($env:JTA_TOKEN) { $headers['Authorization'] = "Bearer $env:JTA_TOKEN" }
    try { Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $Dest -Headers $headers }
    catch { throw "Download failed: $Url ($($_.Exception.Message))" }
}

# ---- platform ----------------------------------------------------------------
$cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
switch -Regex ($cpu) {
    '^(AMD64|x86_64)$' { $goarch = 'amd64'; break }
    '^ARM64$'          { $goarch = 'arm64'; break }
    default            { throw "Unsupported CPU architecture: $cpu" }
}
$platform = "windows-$goarch"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("jta-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    # ---- obtain archive + checksums -------------------------------------------
    if ($FromFile) {
        if (-not (Test-Path -LiteralPath $FromFile)) { throw "File not found: $FromFile" }
        $archivePath = (Resolve-Path -LiteralPath $FromFile).Path
        $archive = Split-Path -Leaf $archivePath
        if (-not $Checksums) { $Checksums = Join-Path (Split-Path -Parent $archivePath) 'checksums.txt' }
    } else {
        if ($BaseUrl -like '*CHANGE-ME*') { throw 'No download location configured: set $env:JTA_BASE_URL (see the release notes), or use -FromFile.' }
        $BaseUrl = $BaseUrl.TrimEnd('/')
        if ($Version -eq 'latest') {
            Get-Remote "$BaseUrl/latest/VERSION" (Join-Path $tmp 'VERSION')
            $Version = (Get-Content -LiteralPath (Join-Path $tmp 'VERSION') -Raw).Trim()
            if (-not $Version) { throw 'Could not determine the latest version.' }
        }
        if ($Version -notmatch '^v\d') { throw "Version must look like vX.Y.Z (got '$Version')" }
        $archive = "${Name}_${Version}_windows_${goarch}.zip"
        Write-Host "Downloading $Name $Version for $platform ..."
        $archivePath = Join-Path $tmp $archive
        Get-Remote "$BaseUrl/$Version/$platform/$archive" $archivePath
        $Checksums = Join-Path $tmp 'checksums.txt'
        if (-not $SkipVerify) { Get-Remote "$BaseUrl/$Version/checksums.txt" $Checksums }
    }

    # ---- verify ------------------------------------------------------------------
    if ($SkipVerify) {
        Write-Warning 'Skipping checksum verification.'
    } else {
        if (-not (Test-Path -LiteralPath $Checksums)) { throw "Checksums file not found: $Checksums (use -Checksums <file> or -SkipVerify)" }
        $expected = $null
        foreach ($line in Get-Content -LiteralPath $Checksums) {
            $parts = $line.Trim() -split '\s+', 2
            if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $archive) { $expected = $parts[0].ToLower(); break }
        }
        if (-not $expected) { throw "$archive is not listed in $Checksums" }
        $actual = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLower()
        if ($actual -ne $expected) { throw "SHA-256 mismatch for $archive (expected $expected, got $actual)" }
        Write-Host "Checksum OK ($archive)"
    }

    # ---- install -----------------------------------------------------------------
    $extract = Join-Path $tmp 'x'
    Expand-Archive -LiteralPath $archivePath -DestinationPath $extract -Force
    $exeSrc = Join-Path $extract "$Name.exe"
    if (-not (Test-Path -LiteralPath $exeSrc)) { throw "Archive does not contain $Name.exe" }

    New-Item -ItemType Directory -Force -Path $Prefix | Out-Null
    Copy-Item -LiteralPath $exeSrc -Destination (Join-Path $Prefix "$Name.exe") -Force
    Copy-Item -LiteralPath (Join-Path $extract 'config.sample.yaml') -Destination $Prefix -Force
    Copy-Item -LiteralPath (Join-Path $extract 'README.md') -Destination $Prefix -Force
    Copy-Item -LiteralPath (Join-Path $extract 'examples') -Destination $Prefix -Recurse -Force
    $exe = Join-Path $Prefix "$Name.exe"
    Unblock-File -LiteralPath $exe -ErrorAction SilentlyContinue

    Write-Host "Installed $exe"
    & $exe version

    # ---- next steps ---------------------------------------------------------------
    Write-Host ''
    $onPath = ($env:Path -split ';') -contains $Prefix
    if (-not $onPath) {
        Write-Host "NOTE: $Prefix is not on your PATH. To add it for your user (takes effect in new terminals):"
        Write-Host "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path','User') + ';$Prefix', 'User')"
    }
    if (Get-Command jf -ErrorAction SilentlyContinue) {
        Write-Host "JFrog CLI found: $((Get-Command jf).Source)"
    } else {
        Write-Warning 'The JFrog CLI (jf) was not found on PATH. It is required. Install it from https://jfrog.com/getcli/'
    }
    Write-Host @"

Next steps:
  1. Copy-Item "$Prefix\config.sample.yaml" config.yaml     # then edit it
  2. & "$exe" validate --config config.yaml
  3. & "$exe" run-once --config config.yaml --dry-run
  Run it at boot: $Prefix\examples\windows-task-scheduler.ps1
"@
}
finally {
    Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
