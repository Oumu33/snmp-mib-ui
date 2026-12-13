<#
.SYNOPSIS
 IF-MIB 组播/广播 4 计数选集扩容（25 台，走平台正路：点测台账闸）。

.DESCRIPTION
把 device 33（SIM-H3C-01-S6520X）现行 if_mib 选集里的 4 条组播/广播计数
（ifHCInMulticastPkts / ifHCInBroadcastPkts / ifHCOutMulticastPkts / ifHCOutBroadcastPkts，
source=rfc、verify_status=verified、enabled=1）扩到其余 25 台。
每台顺序（不可乱）：
  1) GET /api/oid-selections?device_id=<id>&module=if_mib —— 现行 12 条完整存档；
  2) POST /api/devices/<id>/oid-test {"oid":"<列OID>","walk":true} —— 4 条逐条点测（表列必须 walk）；
  3) 4 条全过 → POST /api/oid-selections（device+module 整组替换）：
     selections = 存档 12 条（7 个入参字段原样，含 enabled=0 的行）+ 新增 4 条（属性照 dev33），共 16 条；
  4) GET 回读核对：恰 16 条、原 12 条逐字段一致、新 4 条 OID/名/enabled/verify_status/source 正确。

红线（脚本硬编码执行，不做开关）：
  - 点测不过（无值/报错/超时/HTTP 非 200）的设备：跳过该台，绝不 POST、绝不改台账、
    绝不改 verify_status 冒充；4 条原始结果全量落证据文件等专线处置。
  - 只动目标设备的 if_mib 选集；其他模块、其他设备、group 维度一律不碰。
  - 回读与预期不符（或 POST 被拒/现行选集条数异常）：立即中止整批，不许继续。

幂等：已是 16 条且 4 条目标行属性精确一致的设备自动跳过（不再点测、不再 POST）；
现行条数既非 12 也非 16（或 16 条但内容对不上）→ 记 abnormal 跳过，不擅动。

.EXAMPLE
  # 试点（device 13）
  powershell -NoProfile -ExecutionPolicy Bypass -File tools\ifmib-expand-.ps1 -Devices 13
  # 批量其余 24 台
  powershell -NoProfile -ExecutionPolicy Bypass -File tools\ifmib-expand-.ps1 -Devices 12,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,34,35,36,40
  # 全量重跑（已完成的台自动跳过）
  powershell -NoProfile -ExecutionPolicy Bypass -File tools\ifmib-expand-.ps1

退出码：0=全部成功或干净跳过；2=有设备被跳过（点测不过/abnormal，未动数据）；3=回读不符/POST 被拒，已中止整批。

证据：内部台账<id>/
  archive-before.json / oidtest-<名>.json / post-response.json / readback-after.json / verdict.json
  以及 _run-*.log 与 _summary.json。
#>
[CmdletBinding()]
param(
  [string]$BaseUrl = 'http://192.0.2.143:3001',
  # 目标 25 台（device 33 为来源台，不碰；其余设备/模块一律不碰）
  [string]$Devices = '12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,34,35,36,40',
  [string]$EvidenceDir = ''
)

$ErrorActionPreference = 'Stop'

# ---------- 常量 ----------
$SelModule  = 'if_mib'
# 新增 4 条（属性照 dev33 现行行：enabled=1、verify_status=verified、source=rfc、source_ref=null、metric_key=null）
$NewTargets = @(
  @{ oid = '1.3.6.1.2.1.31.1.1.1.8';  name = 'ifHCInMulticastPkts'  },
  @{ oid = '1.3.6.1.2.1.31.1.1.1.9';  name = 'ifHCInBroadcastPkts'  },
  @{ oid = '1.3.6.1.2.1.31.1.1.1.12'; name = 'ifHCOutMulticastPkts' },
  @{ oid = '1.3.6.1.2.1.31.1.1.1.13'; name = 'ifHCOutBroadcastPkts' }
)
# POST /api/oid-selections 入参允许的 7 字段（backend/internal/repo/oidselections.go OIDSelectionInput）
$SelFields = @('oid','oid_name','metric_key','enabled','source','source_ref','verify_status')

if (-not $EvidenceDir) {
  $EvidenceDir = Join-Path $PSScriptRoot '..\prep\ifmib-expand--20261129-evidence'
}
$EvidenceDir = [System.IO.Path]::GetFullPath($EvidenceDir)
if (-not (Test-Path $EvidenceDir)) { New-Item -ItemType Directory -Path $EvidenceDir -Force | Out-Null }

$Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
$LogPath = Join-Path $EvidenceDir ('_run-' + (Get-Date -Format 'yyyyMMdd-HHmmss') + '.log')

function Log {
  param([string]$Msg)
  $line = ('[{0}] {1}' -f (Get-Date -Format 'HH:mm:ss'), $Msg)
  Write-Output $line
  Add-Content -Path $LogPath -Value $line -Encoding UTF8
}

function Write-Evidence {
  param([string]$Sub, [string]$Name, [object]$Obj)
  $dir = Join-Path $EvidenceDir $Sub
  if (-not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
  $json = $Obj | ConvertTo-Json -Depth 8
  [System.IO.File]::WriteAllText((Join-Path $dir $Name), $json, $Utf8NoBom)
}

# ---------- HTTP ----------
function Invoke-Api {
  param([string]$Method, [string]$Path, [string]$BodyJson = $null, [int]$TimeoutSec = 30)
  $uri = $BaseUrl.TrimEnd('/') + $Path
  try {
    if ($null -ne $BodyJson -and $BodyJson -ne '') {
      $bytes = [System.Text.Encoding]::UTF8.GetBytes($BodyJson)
      return Invoke-RestMethod -Uri $uri -Method $Method -Body $bytes `
        -ContentType 'application/json; charset=utf-8' -TimeoutSec $TimeoutSec
    }
    return Invoke-RestMethod -Uri $uri -Method $Method -TimeoutSec $TimeoutSec
  } catch {
    $detail = $_.Exception.Message
    try {
      $resp = $_.Exception.Response
      if ($null -ne $resp) {
        $sr = New-Object System.IO.StreamReader($resp.GetResponseStream())
        $detail = $sr.ReadToEnd()
      }
    } catch { }
    throw ("HTTP {0} {1} 失败: {2}" -f $Method, $Path, $detail)
  }
}

# ---------- 行字段工具 ----------
function Get-Field {
  param($Row, [string]$Name)
  $p = $Row.PSObject.Properties[$Name]
  if ($null -ne $p) { return $p.Value }
  return $null
}

# GET 回读行 → POST 入参 7 字段投影（原样，不改任何值）
function FieldsFromRow {
  param($Row)
  $o = [ordered]@{}
  foreach ($f in $SelFields) { $o[$f] = Get-Field $Row $f }
  return [pscustomobject]$o
}

function New-TargetRow {
  param($T)
  return [pscustomobject][ordered]@{
    oid           = $T.oid
    oid_name      = $T.name
    metric_key    = $null
    enabled       = 1
    source        = 'rfc'
    source_ref    = $null
    verify_status = 'verified'
  }
}

# 7 字段逐字段比较（null 感知；enabled 按整数；其余按序数字符串精确比较）
function SelEquals {
  param($A, $B)
  foreach ($f in $SelFields) {
    $av = Get-Field $A $f
    $bv = Get-Field $B $f
    if ($f -eq 'enabled') {
      if ($null -eq $av -and $null -eq $bv) { continue }
      if ($null -eq $av -or $null -eq $bv) { return $false }
      if ([int]$av -ne [int]$bv) { return $false }
    } else {
      $aNull = ($null -eq $av)
      $bNull = ($null -eq $bv)
      if ($aNull -ne $bNull) { return $false }
      if (-not $aNull -and (-not [string]::Equals([string]$av, [string]$bv, [System.StringComparison]::Ordinal))) { return $false }
    }
  }
  return $true
}

# ---------- 主流程 ----------
$deviceIds = @($Devices.Split(',') | ForEach-Object { [int]$_.Trim() } | Where-Object { $_ -gt 0 })
Log (" if_mib 扩容开始：BaseUrl={0}，设备={1}" -f $BaseUrl, ($deviceIds -join ','))

$summary = New-Object System.Collections.Generic.List[object]
$aborted = $false
$skipped = 0
$done    = 0

foreach ($id in $deviceIds) {
  $sub = 'device-{0}' -f $id
  Log ('== device {0} ==' -f $id)

  # 1) 现行选集存档
  try {
    $cur = Invoke-Api 'GET' ('/api/oid-selections?device_id={0}&module={1}' -f $id, $SelModule)
  } catch {
    Log ('!! device {0} 现行选集读取失败：{1} —— 记 abnormal 跳过（不擅动）' -f $id, $_)
    $summary.Add([pscustomobject]@{ device = $id; result = 'abnormal'; detail = "GET 现行选集失败: $_" })
    $skipped++
    continue
  }
  Write-Evidence $sub 'archive-before.json' $cur
  $rows = @($cur.data)
  $total = [int]$cur.total
  Log ('  1) 现行 if_mib 选集 {0} 条（已存档 archive-before.json）' -f $total)

  # 幂等：已扩到 16 条 → 校验内容后跳过
  if ($total -eq 16) {
    $ok = $true; $reason = ''
    foreach ($t in $NewTargets) {
      $m = @($rows | Where-Object { (Get-Field $_ 'oid') -eq $t.oid })
      if ($m.Count -ne 1) { $ok = $false; $reason = '目标 OID {0} 缺失或重复' -f $t.oid; break }
      if (-not (SelEquals (FieldsFromRow $m[0]) (New-TargetRow $t))) { $ok = $false; $reason = '目标 OID {0} 属性不符' -f $t.oid; break }
    }
    if ($ok) {
      $oids = @($rows | ForEach-Object { Get-Field $_ 'oid' })
      if (($oids | Select-Object -Unique).Count -ne 16) { $ok = $false; $reason = '存在重复 OID' }
    }
    if ($ok) {
      Log ('  -> 已是 16 条且 4 条目标行属性精确一致：跳过（幂等）')
      $summary.Add([pscustomobject]@{ device = $id; result = 'skipped-already-done'; detail = '回读 16 条、目标 4 条属性一致' })
      $skipped++
    } else {
      Log ('  -> 16 条但内容对不上（{0}）：记 abnormal 跳过，不擅动' -f $reason)
      $summary.Add([pscustomobject]@{ device = $id; result = 'abnormal'; detail = $reason })
      $skipped++
    }
    continue
  }

  # 现行条数非 12 → 异常态，不擅动（整组替换漏一条就是删一条，基线不明就不动手）
  if ($total -ne 12) {
    Log ('  -> 现行 {0} 条（既非 12 也非 16）：记 abnormal 跳过，不擅动' -f $total)
    $summary.Add([pscustomobject]@{ device = $id; result = 'abnormal'; detail = "现行 {0} 条，预期 12 条" -f $total })
    $skipped++
    continue
  }

  $archive = @($rows | ForEach-Object { FieldsFromRow $_ })
  $oids = @($archive | ForEach-Object { Get-Field $_ 'oid' })
  if (($oids | Select-Object -Unique).Count -ne 12) {
    Log ('  -> 现行 12 条含重复 OID：记 abnormal 跳过')
    $summary.Add([pscustomobject]@{ device = $id; result = 'abnormal'; detail = '现行选集含重复 OID' })
    $skipped++
    continue
  }
  $dup = @($NewTargets | Where-Object { $oids -contains $_.oid })
  if ($dup.Count -gt 0) {
    Log ('  -> 现行选集已含目标 OID（{0}）：记 abnormal 跳过' -f (($dup | ForEach-Object { $_.oid }) -join ','))
    $summary.Add([pscustomobject]@{ device = $id; result = 'abnormal'; detail = '现行选集已含目标 OID' })
    $skipped++
    continue
  }

  # 2) 点测 4 条（walk；台账闸要求最近一笔 ok 且有出值）。任一条不过也把 4 条测完留全量证据。
  $testResults = @()
  $allPass = $true
  foreach ($t in $NewTargets) {
    $body = ConvertTo-Json -Compress -InputObject @{ oid = $t.oid; walk = $true }
    $rec = [pscustomobject]@{ oid = $t.oid; name = $t.name; classification = ''; value_count = 0; sample = ''; pass = $false }
    try {
      $tr = Invoke-Api 'POST' ('/api/devices/{0}/oid-test' -f $id) $body 90
      Write-Evidence $sub ('oidtest-{0}.json' -f $t.name) $tr
      $d = $tr.data
      $rec.classification = [string](Get-Field $d 'classification')
      $vals = @(Get-Field $d 'values')
      $rec.value_count = $vals.Count
      if ($vals.Count -gt 0) {
        $v0 = $vals[0]
        $s = Get-Field $v0 'value'
        if ([string]::IsNullOrEmpty($s)) { $s = Get-Field $v0 'value_raw' }
        $rec.sample = [string]$s
      }
    } catch {
      Write-Evidence $sub ('oidtest-{0}-ERROR.json' -f $t.name) @{ oid = $t.oid; error = "$_" }
      $rec.classification = 'http_error'
      $rec.sample = "$_"
    }
    $rec.pass = ($rec.classification -eq 'ok') -and ($rec.value_count -gt 0)
    $testResults += $rec
    if (-not $rec.pass) { $allPass = $false }
    Log ('  2) 点测 {0}（{1}）：classification={2} value_count={3} sample={4} pass={5}' -f `
      $t.name, $t.oid, $rec.classification, $rec.value_count, $rec.sample, $rec.pass)
  }

  if (-not $allPass) {
    # 红线：点测不过 → 跳过该台，绝不 POST、绝不绕闸
    Log ('  -> 点测未全过：跳过该台（不 POST、不改台账、不改 verify_status），原始结果已落证据')
    $summary.Add([pscustomobject]@{
      device = $id; result = 'skipped-test-failed'
      detail = ($testResults | ForEach-Object { '{0}={1}/cnt={2}' -f $_.name, $_.classification, $_.value_count }) -join '; '
      tests  = $testResults
    })
    $skipped++
    continue
  }

  # 3) 整组替换 POST：存档 12 条原样 + 新增 4 条（属性照 dev33）＝ 16 条，POST 前逐条数清
  $sel = @()
  foreach ($a in $archive) { $sel += $a }
  foreach ($t in $NewTargets) { $sel += (New-TargetRow $t) }
  if ($sel.Count -ne 16) {
    Log ('  !! 合成 selections 共 {0} 条 ≠ 16：中止整批（程序性错误）' -f $sel.Count)
    $aborted = $true
    break
  }
  $postBody = ConvertTo-Json -Depth 6 -InputObject ([pscustomobject][ordered]@{
    device_id  = $id
    module     = $SelModule
    selections = $sel
  })
  try {
    $pr = Invoke-Api 'POST' '/api/oid-selections' $postBody 60
    Write-Evidence $sub 'post-response.json' $pr
    Log ('  3) POST /api/oid-selections 200，total={0}' -f $pr.total)
  } catch {
    Log ('  !! device {0} POST 被拒：{1} —— 立即中止整批，不许绕闸' -f $id, $_)
    Write-Evidence $sub 'post-ERROR.json' @{ device = $id; error = "$_"; body_summary = '16 条 selections（存档 12 + 新 4）' }
    $summary.Add([pscustomobject]@{ device = $id; result = 'aborted-post-rejected'; detail = "$_" })
    $aborted = $true
    break
  }

  # 4) 回读核对：恰 16 条；原 12 条逐字段与存档一致；新 4 条 OID/名/enabled/verify_status/source 正确
  $rb = Invoke-Api 'GET' ('/api/oid-selections?device_id={0}&module={1}' -f $id, $SelModule)
  Write-Evidence $sub 'readback-after.json' $rb
  $rbRows = @($rb.data)
  $problems = @()
  if ([int]$rb.total -ne 16) { $problems += ('回读条数 {0} ≠ 16' -f $rb.total) }
  $rbMap = @{}
  foreach ($r in $rbRows) {
    $o = Get-Field $r 'oid'
    if ($rbMap.ContainsKey($o)) { $problems += ('回读 OID 重复: ' + $o) } else { $rbMap[$o] = $r }
  }
  foreach ($a in $archive) {
    $o = Get-Field $a 'oid'
    if (-not $rbMap.ContainsKey($o)) { $problems += ('原行丢失: ' + $o); continue }
    if (-not (SelEquals (FieldsFromRow $rbMap[$o]) $a)) { $problems += ('原行字段不一致: ' + $o) }
  }
  foreach ($t in $NewTargets) {
    $o = $t.oid
    if (-not $rbMap.ContainsKey($o)) { $problems += ('新行丢失: ' + $o); continue }
    if (-not (SelEquals (FieldsFromRow $rbMap[$o]) (New-TargetRow $t))) { $problems += ('新行字段不一致: ' + $o) }
  }

  if ($problems.Count -gt 0) {
    Write-Evidence $sub 'verdict.json' @{ device = $id; result = 'mismatch'; problems = $problems }
    Log ('  !! device {0} 回读与预期不符：{1} —— 立即停止，不许继续批量' -f $id, ($problems -join '；'))
    $summary.Add([pscustomobject]@{ device = $id; result = 'mismatch'; detail = ($problems -join '；') })
    $aborted = $true
    break
  }

  Write-Evidence $sub 'verdict.json' @{ device = $id; result = 'ok'; tests = $testResults; readback_total = 16 }
  Log ('  4) 回读 16 条：原 12 条逐字段一致、新 4 条属性正确 —— 完成')
  $summary.Add([pscustomobject]@{ device = $id; result = 'ok'; detail = '16 条；原 12 条一致；新 4 条 verified' })
  $done++
}

# ---------- 收尾 ----------
$summaryObj = @{
  base_url   = $BaseUrl
  devices    = $deviceIds
  done       = $done
  skipped    = $skipped
  aborted    = $aborted
  results    = $summary
  finished_at = (Get-Date -Format 'yyyy-MM-dd HH:mm:ss')
}
Write-Evidence '' '_summary.json' $summaryObj

Log ('---- 汇总：完成 {0} 台，跳过 {1} 台，中止={2} ----' -f $done, $skipped, $aborted)
$summary | ForEach-Object { Log ('  device {0}: {1} — {2}' -f $_.device, $_.result, $_.detail) }

if ($aborted) { exit 3 }
if ($skipped -gt 0) { exit 2 }
exit 0
