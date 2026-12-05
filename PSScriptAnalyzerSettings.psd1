# PSScriptAnalyzer settings for the PowerShell scripts (CI runs it on Windows
# PowerShell 5.1, and any warning or error fails the build). Rules left out on
# purpose, each for a reason:
@{
    ExcludeRules = @(
        # The scripts are interactive tools: Write-Host is how they talk to the
        # person running them, and their output isn't meant for a pipeline.
        'PSAvoidUsingWriteHost',
        # Names like Get-LogFiles and Format-Bytes read better plural, and
        # they're private functions inside a script, not a module's cmdlets.
        'PSUseSingularNouns',
        # -WhatIf/-Confirm on private helper functions would add code without
        # use: the script's own commands are the confirmation.
        'PSUseShouldProcessForStateChangingFunctions'
    )
}
