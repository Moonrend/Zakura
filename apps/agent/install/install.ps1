# zakura-agent Windows 安装：管理员走 Windows 服务，否则走登录计划任务。
# 控制面在文件头注入配置，安装授权来自一次性命令。
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$Server = $env:ZAKURA_AGENT_SERVER
$Token = if ($env:ZAKURA_AGENT_TOKEN) { $env:ZAKURA_AGENT_TOKEN } else { $RunnerInstallToken }
$env:ZAKURA_AGENT_TOKEN = $null
$Kind = if ($env:ZAKURA_AGENT_KIND) { $env:ZAKURA_AGENT_KIND } else { "computer" }
$Version = if ($env:ZAKURA_AGENT_VERSION) { $env:ZAKURA_AGENT_VERSION } else { "latest" }
$Base = $env:ZAKURA_AGENT_DOWNLOAD_BASE
if (-not $Base) { $Base = "$Server".TrimEnd("/") + "/api/runtime-nodes/agent-binaries" }
foreach ($endpoint in @($Server, $Base)) {
  $parsed = $null
  if (![Uri]::TryCreate($endpoint, [UriKind]::Absolute, [ref]$parsed) -or $parsed.Scheme -ne 'https' -or !$parsed.Host -or $parsed.UserInfo -or $endpoint -match '[?#\\\s]') {
    throw '需要 HTTPS 地址'
  }
}
if ($Token -cnotmatch '\A(ins|rnr)_[a-zA-Z0-9_-]+\z') { throw '无效的节点令牌' }
if ($Kind -notin 'computer','server' -or $Version -notmatch '\A[a-zA-Z0-9._+-]+\z') { throw '无效的节点类型或版本' }
$auto = $Token.StartsWith('ins_')
Write-Host "节点 $InstallNode · $Kind`n控制面 $InstallControl`n连接地址 $Server"
if ($auto) {
  if ($env:ZAKURA_AGENT_CERT_FILE -or $env:ZAKURA_AGENT_KEY_FILE -or $env:ZAKURA_AGENT_CA_FILE) { throw '检测到手动 TLS 配置，未修改已有身份' }
  if (!$InstallControl -or $InstallNode -notmatch '\A[a-zA-Z0-9_-]+\z') { throw '缺少有效的目标设备' }
} elseif (!$env:ZAKURA_AGENT_CERT_FILE -or !$env:ZAKURA_AGENT_KEY_FILE) { throw '请从设备页重新获取一次性安装授权' }
foreach ($path in @($env:ZAKURA_AGENT_CA_FILE, $env:ZAKURA_AGENT_CERT_FILE, $env:ZAKURA_AGENT_KEY_FILE)) {
  if ($path -and ($path -notmatch '^[a-z]:[\\/]' -or $path -match '[\r\n]' -or !(Test-Path -LiteralPath $path -PathType Leaf))) {
    throw 'TLS 文件需要可读的绝对路径'
  }
}

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$url = $Base.TrimEnd('/') + "/windows/$arch"
if ($Version -ne 'latest') { $url += "?version=$Version" }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$isAdmin = ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$local = if ($isAdmin) { $env:PROGRAMDATA } elseif ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { Join-Path $env:USERPROFILE 'AppData\Local' }
$oldDir = Join-Path $local 'zakura\bin'
$oldExe = Join-Path $oldDir 'zakura-agent.exe'
$addressInstance = $InstallInstance
if ($auto) { $InstallInstance = $NodeInstance }
$svc = 'zakura-agent'
if ($InstallInstance) {
  if ($InstallInstance -cnotmatch '\A[a-z0-9.-]{1,65}\z') { throw '无效的服务器标识' }
  $svc = "zakura-agent-$InstallInstance"
} elseif ($auto) { throw '缺少服务器标识' }
$destDir = if ($InstallInstance) { Join-Path $local "zakura\bin-$InstallInstance" } else { $oldDir }
$exe = Join-Path $destDir 'zakura-agent.exe'
$tokenFile = Join-Path $destDir 'agent.token'

# Protect both the credential and the executable before creating either.
$sids = @($identity.User, [Security.Principal.SecurityIdentifier]::new('S-1-5-18'), [Security.Principal.SecurityIdentifier]::new('S-1-5-32-544'))
foreach ($dir in @((Split-Path $destDir), $destDir)) {
  $entry = [IO.Directory]::CreateDirectory($dir)
  if (($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) -or (Get-Acl -LiteralPath $dir).GetOwner([Security.Principal.SecurityIdentifier]) -notin $sids) {
    throw '安装目录不可信'
  }
}
$acl = [Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true, $false)
foreach ($sid in $sids) {
  $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow'))
}
Set-Acl -LiteralPath $destDir -AclObject $acl

# Use Windows system trust. Do not follow even a same-host redirect.
Add-Type -AssemblyName System.Net.Http
$handler = [Net.Http.HttpClientHandler]::new()
$handler.AllowAutoRedirect = $false
$client = [Net.Http.HttpClient]::new($handler)
$stage = Join-Path $destDir ([IO.Path]::GetRandomFileName() + '.exe')
$deviceDir = Join-Path $destDir 'device'
$legacyData = Join-Path $destDir 'legacy-data'
function Test-LegacyAgent {
  if (!$auto -or !$LegacyProof -or !(Test-Path -LiteralPath $oldDir -PathType Container)) { return $false }
  if ((Get-Item -LiteralPath $oldDir).Attributes -band [IO.FileAttributes]::ReparsePoint) { return $false }
  if ($isAdmin) {
    $reg = Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Services\zakura-agent' -ErrorAction SilentlyContinue
    if (!$reg -or $reg.ImagePath -notmatch ('^"?' + [regex]::Escape($oldExe) + '"?( |$)')) { return $false }
    $metadata = @($reg.ImagePath) + @($reg.Environment)
  } else {
    $task = Get-ScheduledTask -TaskName 'zakura-agent' -TaskPath '\' -ErrorAction SilentlyContinue
    if (!$task -or $task.Actions.Count -ne 1) { return $false }
    $action = $task.Actions[0]
    if ($action.Execute.Trim('"') -ne $oldExe -and !($action.WorkingDirectory -eq $oldDir -and $action.Arguments -like '*zakura-agent.exe*')) { return $false }
    $metadata = @($action.Arguments)
    if ($action.WorkingDirectory -eq $oldDir -and (Test-Path -LiteralPath "$oldDir\agent.env")) { $metadata += Get-Content -LiteralPath "$oldDir\agent.env" }
  }
  if ($metadata -contains "ZAKURA_AGENT_TOKEN_FILE=$oldDir\agent.token") {
    $metadata += [IO.File]::ReadAllText("$oldDir\agent.token")
  } elseif ($metadata -contains "ZAKURA_AGENT_DEVICE_DIR=$oldDir\device") {
    $metadata += [IO.File]::ReadAllText("$oldDir\device\identity.json")
  }
  $metadata | & $stage -match-legacy $LegacyProof -node-id $InstallNode -control $InstallControl -server $Server -kind $Kind
  return $LASTEXITCODE -eq 0
}
$migrate = $false
$previous = @()
$lock = $null
try {
try {
  $client.DefaultRequestHeaders.Authorization = [Net.Http.Headers.AuthenticationHeaderValue]::new('Bearer', $Token)
  if ($auto) { $client.DefaultRequestHeaders.Add('X-Zakura-Node', $InstallNode) }
  $response = $client.GetAsync($url, [Net.Http.HttpCompletionOption]::ResponseHeadersRead).GetAwaiter().GetResult()
  if ([int]$response.StatusCode -ne 200) { throw '下载代理失败；不允许重定向' }
  $stream = [IO.File]::Open($stage, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write)
  try {
    $response.Content.CopyToAsync($stream).GetAwaiter().GetResult()
    if ($stream.Length -eq 0) { throw '代理文件为空' }
  } finally { $stream.Dispose() }
  if ($auto) {
    $baseDir = Split-Path $destDir
    if ($Kind -eq 'computer') {
      $lock = [IO.File]::Open((Join-Path $baseDir '.computer-install'), 'OpenOrCreate', 'ReadWrite', 'None')
    }
    $plan = @(& $stage -install-plan $baseDir -node-id $InstallNode -control $InstallControl -server $Server -kind $Kind)
    if ($LASTEXITCODE -ne 0 -or !$plan.Count -or $plan[0] -cnotin @($NodeInstance, $addressInstance)) { throw '无法识别安装目标，请更新服务器上的 Agent 安装包。' }
    $previous = @($plan | Select-Object -Skip 1)
    if ($plan[0] -ceq $addressInstance) {
      $InstallInstance = $addressInstance
      $svc = "zakura-agent-$InstallInstance"
      $destDir = Join-Path $baseDir "bin-$InstallInstance"
      if (((Get-Item -LiteralPath $destDir).Attributes -band [IO.FileAttributes]::ReparsePoint) -or (Get-Acl -LiteralPath $destDir).GetOwner([Security.Principal.SecurityIdentifier]) -notin $sids) { throw '安装目录不可信' }
      $exe = Join-Path $destDir 'zakura-agent.exe'
      $deviceDir = Join-Path $destDir 'device'
      $tokenFile = Join-Path $destDir 'agent.token'
      $legacyData = Join-Path $destDir 'legacy-data'
    }
    if (Test-Path -LiteralPath $tokenFile) { throw '已有手动安装，未修改设备身份' }
    if (!(Test-Path -LiteralPath (Join-Path $deviceDir 'identity.json'))) {
      if ((Get-Service -Name $svc -ErrorAction SilentlyContinue) -or (Get-ScheduledTask -TaskName $svc -ErrorAction SilentlyContinue)) { throw '已存在其他服务配置，未修改设备身份' }
    }
    $entry = [IO.Directory]::CreateDirectory($deviceDir)
    if (($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) -or (Get-Acl -LiteralPath $deviceDir).GetOwner([Security.Principal.SecurityIdentifier]) -notin $sids) { throw '设备目录不可信' }
    Set-Acl -LiteralPath $deviceDir -AclObject $acl
    $Token | & $stage -prepare-device $deviceDir -node-id $InstallNode -control $InstallControl -server $Server -kind $Kind
    if ($LASTEXITCODE -ne 0) { throw '设备身份初始化失败' }
    $migrate = Test-LegacyAgent
    if ($migrate) { [IO.File]::WriteAllText($legacyData, '1') }
  } elseif ((Test-Path -LiteralPath $deviceDir) -or ((Test-Path -LiteralPath $tokenFile) -and [IO.File]::ReadAllText($tokenFile) -cne $Token)) { throw '已有其他设备身份' }
  if ($isAdmin) {
    if (Get-Service -Name $svc -ErrorAction SilentlyContinue) {
      Stop-Service -Name $svc -Force
      sc.exe delete $svc | Out-Null
      Start-Sleep -Seconds 1
    }
  } else {
    Stop-ScheduledTask -TaskName $svc -ErrorAction SilentlyContinue
  }
  Move-Item -LiteralPath $stage -Destination $exe -Force
  if (!$auto -and !(Test-Path -LiteralPath $tokenFile)) {
    [IO.File]::WriteAllText($stage, $Token, [Text.UTF8Encoding]::new($false))
    Move-Item -LiteralPath $stage -Destination $tokenFile
  }
} finally {
  $client.Dispose()
  Remove-Item -LiteralPath $stage -Force -ErrorAction SilentlyContinue
}

$serviceEnv = @("ZAKURA_AGENT_SERVER=$Server", "ZAKURA_AGENT_KIND=$Kind", "ZAKURA_AGENT_INSTANCE=$InstallInstance")
if (Test-Path -LiteralPath $legacyData) { $serviceEnv += 'ZAKURA_AGENT_LEGACY_DATA=1' }
if ($auto) { $serviceEnv += "ZAKURA_AGENT_DEVICE_DIR=$deviceDir" } else { $serviceEnv += "ZAKURA_AGENT_TOKEN_FILE=$tokenFile" }
foreach ($name in 'ZAKURA_AGENT_CA_FILE','ZAKURA_AGENT_CERT_FILE','ZAKURA_AGENT_KEY_FILE') {
  $value = [Environment]::GetEnvironmentVariable($name)
  if ($value) { $serviceEnv += "$name=$value" }
}
if ($isAdmin) {
  New-Service -Name $svc -DisplayName "Zakura Agent $InstallInstance" -Description "$Kind $Server ($InstallNode)" -BinaryPathName ('"' + $exe + '"') -StartupType Automatic | Out-Null
  New-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Services\$svc" -Name Environment -PropertyType MultiString -Value $serviceEnv -Force | Out-Null
  Start-Service -Name $svc
  Write-Host "已安装并启动 Windows 服务 $svc"
} else {
  # A logon task has no service Environment key. Only paths go in this file.
  $serviceEnv | Set-Content -LiteralPath (Join-Path $destDir 'agent.env') -Encoding UTF8
  $argsText = '-NoProfile -NonInteractive -Command "Get-Content -LiteralPath .\agent.env | ForEach-Object { $n,$v = $_ -split ''='',2; Set-Item -Path Env:$n -Value $v }; & .\zakura-agent.exe"'
  $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument $argsText -WorkingDirectory $destDir
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $identity.Name
  $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero)
  Register-ScheduledTask -TaskName $svc -Description "$Kind $Server ($InstallNode)" -Action $action -Trigger $trigger -Settings $settings -User $identity.Name -RunLevel Limited -Force | Out-Null
  Start-ScheduledTask -TaskName $svc
  Write-Host "无管理员权限：已注册登录计划任务 $svc"
}
if ($migrate -or ($Kind -eq 'computer' -and $previous.Count)) {
  for ($i = 0; $i -lt 12; $i++) {
    & $exe -check-device $deviceDir -node-id $InstallNode -control $InstallControl -server $Server -kind $Kind
    if ($LASTEXITCODE -eq 0) { break }
    Start-Sleep -Seconds 1
  }
  if ($LASTEXITCODE -ne 0) { throw '新设备尚未连接，已保留原服务。' }
}
if ($Kind -eq 'computer' -and $previous.Count) {
  foreach ($name in $previous) {
    if ($name -cnotmatch '\A[a-z0-9.-]{1,65}\z' -or $name -eq $InstallInstance) { throw '无效的旧服务标识' }
    $prior = "zakura-agent-$name"
    $folder = Join-Path $baseDir "bin-$name"
    $program = Join-Path $folder 'zakura-agent.exe'
    if ($isAdmin) {
      $reg = Get-ItemProperty -LiteralPath "HKLM:\SYSTEM\CurrentControlSet\Services\$prior" -ErrorAction SilentlyContinue
      if (!$reg -or $reg.ImagePath.Trim('"') -ne $program -or $reg.Environment -notcontains "ZAKURA_AGENT_DEVICE_DIR=$folder\device") { continue }
      Stop-Service -Name $prior -Force
      sc.exe delete $prior | Out-Null
      if ($LASTEXITCODE -ne 0) { throw '无法移除原直连服务' }
    } else {
      $task = Get-ScheduledTask -TaskName $prior -TaskPath '\' -ErrorAction SilentlyContinue
      if (!$task -or $task.Actions.Count -ne 1 -or $task.Actions[0].WorkingDirectory -ne $folder -or $task.Actions[0].Execute -ne 'powershell.exe' -or $task.Actions[0].Arguments -ne $argsText) { continue }
      if ($task.Principal.UserId -notin @($identity.Name, $identity.User.Value)) { continue }
      $priorEnv = Get-Content -LiteralPath (Join-Path $folder 'agent.env') -ErrorAction SilentlyContinue
      if ($priorEnv -notcontains "ZAKURA_AGENT_DEVICE_DIR=$folder\device" -or $priorEnv -notcontains 'ZAKURA_AGENT_KIND=computer') { continue }
      Stop-ScheduledTask -TaskName $prior -TaskPath '\'
      Unregister-ScheduledTask -TaskName $prior -TaskPath '\' -Confirm:$false
    }
    foreach ($path in @($program, "$program.bak", "$folder\agent.env", "$folder\device\identity.json")) {
      if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path -Force }
    }
    Write-Host "已移除原直连服务 $prior，工作区数据已保留。"
  }
}
if ($migrate) {
  $stage = $exe
  if (Test-LegacyAgent) {
    if ($isAdmin) {
      Stop-Service -Name 'zakura-agent' -Force
      sc.exe delete zakura-agent | Out-Null
      if ($LASTEXITCODE -ne 0) { throw '无法移除旧版服务' }
    } else {
      Stop-ScheduledTask -TaskName 'zakura-agent' -TaskPath '\'
      Unregister-ScheduledTask -TaskName 'zakura-agent' -TaskPath '\' -Confirm:$false
    }
    foreach ($path in @($oldExe, "$oldExe.bak")) {
      if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path -Force }
    }
    Write-Host '已移除此设备的旧版服务，保留工作区数据。'
  }
}
} finally {
  if ($lock) { $lock.Dispose() }
}
