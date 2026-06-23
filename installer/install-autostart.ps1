# Register both bandwidth-monitor pieces as scheduled tasks that run at user
# logon: the Go backend (polling daemon, serves localhost:8765) and the
# Electron widget UI. Run from any directory.

$ErrorActionPreference = 'Stop'

$scriptRoot  = Split-Path -Parent $MyInvocation.MyCommand.Definition
$projectRoot = Split-Path -Parent $scriptRoot
$backendDir  = Join-Path $projectRoot 'backend'
$appDir      = Join-Path $projectRoot 'app'
$backendExe  = Join-Path $backendDir 'bandwidth-monitor.exe'
$electronExe = Join-Path $appDir 'node_modules\electron\dist\electron.exe'

if (-not (Test-Path $backendExe)) {
  Write-Error "Backend binary not found at $backendExe. Build it: cd backend; go build -o bandwidth-monitor.exe ."
  exit 1
}
if (-not (Test-Path $electronExe)) {
  Write-Error "Electron not installed at $electronExe. Install dependencies: cd app; npm install"
  exit 1
}

function Register-LogonTask {
  param(
    [string]$Name,
    [string]$Exe,
    [string]$Arguments,
    [string]$WorkingDir,
    [string]$Description
  )

  $existing = Get-ScheduledTask -TaskName $Name -ErrorAction SilentlyContinue
  if ($existing) {
    Unregister-ScheduledTask -TaskName $Name -Confirm:$false
    Write-Output "Removed existing task '$Name'."
  }

  if ($Arguments) {
    $action = New-ScheduledTaskAction -Execute $Exe -Argument $Arguments -WorkingDirectory $WorkingDir
  } else {
    $action = New-ScheduledTaskAction -Execute $Exe -WorkingDirectory $WorkingDir
  }
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
  $settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -StartWhenAvailable `
    -RestartCount 3 `
    -RestartInterval (New-TimeSpan -Minutes 1) `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -Hidden

  Register-ScheduledTask `
    -TaskName $Name `
    -Action $action `
    -Trigger $trigger `
    -Settings $settings `
    -Description $Description `
    -RunLevel Limited | Out-Null

  Write-Output "Registered '$Name'."
}

Register-LogonTask `
  -Name 'BandwidthMonitorBackend' `
  -Exe $backendExe `
  -Arguments '' `
  -WorkingDir $backendDir `
  -Description 'Polls Huawei router for bandwidth counters and serves them on localhost:8765.'

Register-LogonTask `
  -Name 'BandwidthMonitorUI' `
  -Exe $electronExe `
  -Arguments '.' `
  -WorkingDir $appDir `
  -Description 'Electron widget UI that displays bandwidth usage.'

Write-Output ''
Write-Output 'Starting both now so you do not need to log out and back in...'
Start-ScheduledTask -TaskName 'BandwidthMonitorBackend'
Start-Sleep -Seconds 2
Start-ScheduledTask -TaskName 'BandwidthMonitorUI'
Start-Sleep -Seconds 3

try {
  $health = Invoke-RestMethod -Uri 'http://127.0.0.1:8765/api/health' -TimeoutSec 5
  Write-Output ('Backend is up: ' + ($health | ConvertTo-Json -Compress))
} catch {
  Write-Warning 'Backend started but /api/health is not responding yet. Check Task Scheduler if it does not come up within 30s.'
}
