# Makes Chrome re-read its policies as soon as Focus Lock changes the block list,
# instead of at Chrome's own 15-minute check. Optional; not part of Setup.
#
#   -Install    copy this script to Program Files, register a SYSTEM task that
#               runs it, and check that its signal arrives (removed again if not)
#   -Uninstall  remove the task and the copy
#   (neither)   watch the block list; this is what the task runs
#
# Chrome does not watch the registry. It waits for a Group Policy notification,
# and Windows refuses to let even an elevated process send one, hence SYSTEM.
# The task runs a copy only admins can change and takes no input from the user.
#
# Sleep: the watcher is suspended with the PC and carries on after it wakes. The
# enforcer lifts an expired block a few seconds after waking, and that change is
# picked up like any other.
param([switch]$Install, [switch]$Uninstall)

$ErrorActionPreference = 'Stop'
$taskName = 'FocusLock Chrome Policy Reload'
$dir = Join-Path $env:ProgramFiles 'FocusLock Chrome Policy Reload'
$script = Join-Path $dir 'chrome_policy_reload.ps1'
$log = Join-Path $dir 'reload.log'
$listKey = 'HKLM:\SOFTWARE\Policies\Google\Chrome\URLBlocklist'

function Add-NativeMethods {
    Add-Type -Namespace FocusLock -Name GroupPolicy -MemberDefinition @'
[DllImport("userenv.dll", CharSet = CharSet.Unicode)]
public static extern uint GenerateGPNotification(bool machine, string product, uint options);
[DllImport("userenv.dll", SetLastError = true)]
public static extern bool RegisterGPNotification(IntPtr handle, bool machine);
[DllImport("userenv.dll", SetLastError = true)]
public static extern bool UnregisterGPNotification(IntPtr handle);
'@
}

function Write-Log([string]$Message) {
    if ((Test-Path $log) -and (Get-Item $log).Length -gt 100KB) { Remove-Item $log }
    Add-Content -Path $log -Value "$(Get-Date -Format s) $Message"
}

# The block list as one string; empty when there is none.
function Get-BlockList {
    $key = Get-Item -Path $listKey -ErrorAction SilentlyContinue
    if (-not $key) { return '' }
    return (@($key.GetValueNames() | Sort-Object | ForEach-Object { "$_=$($key.GetValue($_))" }) -join "`n")
}

function Send-PolicyNotification {
    return [FocusLock.GroupPolicy]::GenerateGPNotification($true, 'Focus Lock', 0)
}

function Start-Watch {
    Add-NativeMethods
    $sent = $null      # nothing signalled yet, so the first pass always signals
    $previous = $null
    while ($true) {
        try {
            $current = Get-BlockList
            # Wait for two equal reads, so a half-written list is not announced.
            if ($current -ceq $previous -and $current -cne $sent) {
                $code = Send-PolicyNotification
                $sent = $current
                $count = @($current -split "`n" | Where-Object { $_ }).Count
                Write-Log "Block list now has $count entries; reload signal returned $code (0 = sent)."
            }
            $previous = $current
        } catch {
            # For example, the key was deleted between opening and reading it.
            try { Write-Log "Error: $_" } catch { $null = $_ }
        }
        Start-Sleep -Seconds 2
    }
}

function Remove-Reloader {
    if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
        Stop-ScheduledTask -TaskName $taskName
        Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
        Start-Sleep -Seconds 1
    }
    foreach ($file in @($script, $log)) {
        if (Test-Path $file) { Remove-Item -Path $file -Force }
    }
    if ((Test-Path $dir) -and -not (Get-ChildItem $dir -Force)) { Remove-Item -Path $dir }
}

function Install-Reloader {
    Remove-Reloader
    $null = New-Item -ItemType Directory -Path $dir -Force
    Copy-Item -Path $PSCommandPath -Destination $script

    $powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $action = New-ScheduledTaskAction -Execute $powershell `
        -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$script`""
    $principal = New-ScheduledTaskPrincipal -UserId 'S-1-5-18' -LogonType ServiceAccount
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew `
        -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
    $null = Register-ScheduledTask -TaskName $taskName -Action $action -Principal $principal `
        -Settings $settings -Trigger (New-ScheduledTaskTrigger -AtStartup)

    # The watcher signals once when it starts. Listen for that the way Chrome does.
    Add-NativeMethods
    $signal = New-Object System.Threading.AutoResetEvent $false
    $handle = $signal.SafeWaitHandle.DangerousGetHandle()
    if (-not [FocusLock.GroupPolicy]::RegisterGPNotification($handle, $true)) {
        throw 'Could not listen for the Group Policy notification.'
    }
    try {
        Start-ScheduledTask -TaskName $taskName
        Write-Host 'Checking that the signal arrives (up to 30 seconds)...'
        return $signal.WaitOne(30000)
    } finally {
        $null = [FocusLock.GroupPolicy]::UnregisterGPNotification($handle)
    }
}

if (-not ($Install -or $Uninstall)) {
    Start-Watch
    return
}

$identity = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $identity.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this from an administrator PowerShell.'
}

if ($Uninstall) {
    Remove-Reloader
    Write-Host 'Removed.'
    return
}

$ok = $false
try {
    $ok = Install-Reloader
    if (Test-Path $log) { Get-Content $log | Write-Host }
} finally {
    if (-not $ok) { Remove-Reloader }
}
if ($ok) {
    Write-Host 'WORKS: the signal arrived. The watcher is running and starts with Windows.' -ForegroundColor Green
} else {
    Write-Host 'DOES NOT WORK on this PC: no signal arrived. Everything was removed again.' -ForegroundColor Red
}
