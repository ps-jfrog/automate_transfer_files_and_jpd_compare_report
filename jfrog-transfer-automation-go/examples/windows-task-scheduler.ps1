<#
.SYNOPSIS
  Registers a Windows Scheduled Task that starts the jfrog-transfer-automation scheduler at boot.

.DESCRIPTION
  The task runs jfrog-transfer-automation.exe directly; no other runtime is needed.
  Run from an elevated PowerShell. The task runs as the given user (default: you) because
  `jf` server configuration (jf config add ...) is per-user; SYSTEM would not see it.

.EXAMPLE
  .\windows-task-scheduler.ps1 -ConfigPath C:\transfer\config.yaml

.EXAMPLE
  # Remove it again
  Unregister-ScheduledTask -TaskName JfrogTransferAutomation -Confirm:$false
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$ConfigPath,
    [string]$ExePath = (Join-Path $env:LOCALAPPDATA 'jfrog-transfer-automation\jfrog-transfer-automation.exe'),
    [string]$TaskName = 'JfrogTransferAutomation',
    [string]$RunAsUser = "$env:USERDOMAIN\$env:USERNAME"
)

$ErrorActionPreference = 'Stop'

if (-not (Test-Path -LiteralPath $ExePath)) { throw "Executable not found: $ExePath (use -ExePath)" }
if (-not (Test-Path -LiteralPath $ConfigPath)) { throw "Config not found: $ConfigPath" }
$ExePath = (Resolve-Path -LiteralPath $ExePath).Path
$ConfigPath = (Resolve-Path -LiteralPath $ConfigPath).Path

# Do not pass --background: Task Scheduler already runs it detached from any console.
$action = New-ScheduledTaskAction -Execute $ExePath `
    -Argument "scheduler --config `"$ConfigPath`"" `
    -WorkingDirectory (Split-Path -Parent $ConfigPath)
$trigger = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 5) `
    -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -MultipleInstances IgnoreNew

$cred = Get-Credential -UserName $RunAsUser -Message 'Password of the account that owns the jf configuration'
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Settings $settings `
    -User $cred.UserName -Password $cred.GetNetworkCredential().Password `
    -RunLevel Highest -Description 'JFrog transfer automation scheduler' -Force | Out-Null

Write-Host "Registered task '$TaskName'. Start it now with:  Start-ScheduledTask -TaskName $TaskName"
Write-Host "Logs are written under the output_dir configured in $ConfigPath."
