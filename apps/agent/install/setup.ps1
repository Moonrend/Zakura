param([string]$RunnerInstallToken)
$ErrorActionPreference = 'Stop'
if ($RunnerInstallToken -cnotmatch '\Ains_[0-9]+_[a-zA-Z0-9_-]{43}\z') { throw 'Invalid installation grant' }
$env:ZAKURA_AGENT_TOKEN = $null
$response = Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -Headers @{Authorization="Bearer $RunnerInstallToken"} -Uri __INSTALL_URL__
if ($response.StatusCode -ne 200 -or !$response.Content) { throw 'Install download failed' }
& ([ScriptBlock]::Create($response.Content))
