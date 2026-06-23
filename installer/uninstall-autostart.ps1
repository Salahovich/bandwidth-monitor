$ErrorActionPreference = 'Stop'

$tasks = @('BandwidthMonitorBackend', 'BandwidthMonitorUI')

foreach ($name in $tasks) {
  $existing = Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue
  if (-not $existing) {
    Write-Output "Task '$name' is not registered."
    continue
  }
  try { Stop-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue } catch {}
  Unregister-ScheduledTask -TaskName $name -Confirm:$false
  Write-Output "Removed task '$name'."
}

# Stop running processes too.
Get-Process bandwidth-monitor -ErrorAction SilentlyContinue | Stop-Process -Force
Get-Process electron -ErrorAction SilentlyContinue | Stop-Process -Force
Write-Output 'Stopped any running bandwidth-monitor / electron processes.'
