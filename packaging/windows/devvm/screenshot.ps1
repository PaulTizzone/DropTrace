<#
.SYNOPSIS
  Saves a PNG of the whole screen, on the Windows development VM (issue #57).
  Run in the signed-in desktop (desktop.ps1 -Screenshot PATH), not over SSH
  directly: an SSH session has no screen. Not for test machines or installed
  systems.
#>
param([Parameter(Mandatory)] [string] $Path)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
# Screen pixels, not scaled ones, whatever the display scaling.
Add-Type -Namespace DevVM -Name Dpi -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();'
[DevVM.Dpi]::SetProcessDPIAware() | Out-Null
$b = [System.Windows.Forms.SystemInformation]::VirtualScreen
$bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
$g = [System.Drawing.Graphics]::FromImage($bmp)
try {
    $g.CopyFromScreen($b.Left, $b.Top, 0, 0, $bmp.Size)
    $bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
} finally {
    $g.Dispose(); $bmp.Dispose()
}
Write-Output "Saved $Path ($($b.Width)x$($b.Height))"
