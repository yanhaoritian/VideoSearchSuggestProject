param(
  [string]$ES_URL = $env:ES_URL,
  [string]$ES_INDEX = $env:ES_INDEX,
  [string]$HTTP_ADDR = $env:HTTP_ADDR,

  [string]$MYSQL_HOST = $env:MYSQL_HOST,
  [string]$MYSQL_PORT = $env:MYSQL_PORT,
  [string]$MYSQL_USER = $env:MYSQL_USER,
  [string]$MYSQL_PASSWORD = $env:MYSQL_PASSWORD,
  [string]$MYSQL_DB = $env:MYSQL_DB,
  [string]$MYSQL_TABLE = $env:MYSQL_TABLE,

  [string]$MYSQL_INIT_LIMIT = $env:MYSQL_INIT_LIMIT,
  [string]$MYSQL_BATCH_SIZE = $env:MYSQL_BATCH_SIZE,
  [string]$MYSQL_SYNC_INTERVAL_SEC = $env:MYSQL_SYNC_INTERVAL_SEC,
  [string]$MYSQL_CURSOR_FILE = $env:MYSQL_CURSOR_FILE,
  [string]$MYSQL_SEARCH_SYNC_MAX_WAIT_SEC = $env:MYSQL_SEARCH_SYNC_MAX_WAIT_SEC,

  [int]$WaitSeconds = 180,
  # Default empty: non-ASCII default in param() can break parsing if quotes are not ASCII (e.g. U+2019).
  [string]$TestKeyword = '',
  [int]$TestPageSize = 5,
  [switch]$KeepRunning,
  # If set, do not Stop-Process on whatever is listening on HTTP port (you must free the port yourself).
  [switch]$NoKillPort
)

$ErrorActionPreference = 'Stop'

# Default search keyword: 周杰伦 (avoid non-ASCII literals in param block)
if ([string]::IsNullOrWhiteSpace($TestKeyword)) {
  $TestKeyword = ([char]0x5468).ToString() + ([char]0x6770).ToString() + ([char]0x4F26).ToString()
}

$projDir = Resolve-Path (Join-Path $PSScriptRoot "..")
$scriptsDir = Resolve-Path $PSScriptRoot

function Get-HttpBaseUrl([string]$httpAddr) {
  if ([string]::IsNullOrWhiteSpace($httpAddr)) { $httpAddr = ":8080" }

  # ":8080" -> "http://127.0.0.1:8080"
  if ($httpAddr -match '^\:(\d+)$') {
    return "http://127.0.0.1:$($Matches[1])"
  }

  # "127.0.0.1:8080" -> "http://127.0.0.1:8080"
  if ($httpAddr -match '^([0-9]{1,3}(\.[0-9]{1,3}){3})\:(\d+)$') {
    return "http://$($Matches[1]):$($Matches[3])"
  }

  # Fallback: treat as port-only
  if ($httpAddr -match '^(\d+)$') {
    return "http://127.0.0.1:$1"
  }

  # Last resort
  return "http://127.0.0.1:8080"
}

function Try-InvokeRest {
  param(
    [Parameter(Mandatory=$true)][string]$Method,
    [Parameter(Mandatory=$true)][string]$Uri,
    [int]$TimeoutSec = 10
  )
  return Invoke-RestMethod -Method $Method -Uri $Uri -TimeoutSec $TimeoutSec
}

function Wait-Until($ConditionScript, [int]$TimeoutSec, [string]$Label) {
  $deadline = (Get-Date).AddSeconds($TimeoutSec)
  while ((Get-Date) -lt $deadline) {
    try {
      if (& $ConditionScript) { return }
    } catch {
      # ignore transient errors
    }
    Start-Sleep -Seconds 1
  }
  throw "Timeout waiting for: $Label"
}

function Get-MetricValue {
  param(
    [Parameter(Mandatory=$true)][string]$MetricName,
    [Parameter(Mandatory=$true)][string]$MetricsText
  )
  # Example line:
  # video_search_mysql_sync_success_total 1
  $m = [regex]::Match($MetricsText, [regex]::Escape($MetricName) + '\s+(\d+)')
  if ($m.Success) { return [int]$m.Groups[1].Value }
  return 0
}

# Join-Path + child "C:" is broken on Windows (produces "...proj\C:"). Use IsPathRooted for MYSQL_CURSOR_FILE.
function Resolve-CursorPath {
  param(
    [string]$RelOrAbs,
    [Parameter(Mandatory=$true)][string]$RootDir
  )
  if ([string]::IsNullOrWhiteSpace($RelOrAbs)) {
    return (Join-Path $RootDir 'data\mysql_cursor.json')
  }
  if ([System.IO.Path]::IsPathRooted($RelOrAbs)) {
    return $RelOrAbs
  }
  return (Join-Path $RootDir $RelOrAbs)
}

if ([string]::IsNullOrWhiteSpace($ES_URL)) { $ES_URL = "http://127.0.0.1:9200" }
if ([string]::IsNullOrWhiteSpace($ES_INDEX)) { $ES_INDEX = "videos" }
if ([string]::IsNullOrWhiteSpace($HTTP_ADDR)) { $HTTP_ADDR = ":8080" }
if ([string]::IsNullOrWhiteSpace($MYSQL_HOST)) { $MYSQL_HOST = "127.0.0.1" }
if ([string]::IsNullOrWhiteSpace($MYSQL_PORT)) { $MYSQL_PORT = "3306" }
if ([string]::IsNullOrWhiteSpace($MYSQL_DB)) { $MYSQL_DB = "video_search" }
if ([string]::IsNullOrWhiteSpace($MYSQL_TABLE)) { $MYSQL_TABLE = "videos" }
if ([string]::IsNullOrWhiteSpace($MYSQL_INIT_LIMIT)) { $MYSQL_INIT_LIMIT = "50" }
if ([string]::IsNullOrWhiteSpace($MYSQL_BATCH_SIZE)) { $MYSQL_BATCH_SIZE = "50" }
if ([string]::IsNullOrWhiteSpace($MYSQL_SYNC_INTERVAL_SEC)) { $MYSQL_SYNC_INTERVAL_SEC = "30" }
if ([string]::IsNullOrWhiteSpace($MYSQL_CURSOR_FILE)) { $MYSQL_CURSOR_FILE = "data/mysql_cursor.json" }
if ([string]::IsNullOrWhiteSpace($MYSQL_SEARCH_SYNC_MAX_WAIT_SEC)) { $MYSQL_SEARCH_SYNC_MAX_WAIT_SEC = "5" }

if ([string]::IsNullOrWhiteSpace($MYSQL_USER)) { throw "MYSQL_USER is empty. Please export/set MYSQL_USER to enable MySQL sync." }

$httpBase = Get-HttpBaseUrl $HTTP_ADDR
$httpPort = if ($HTTP_ADDR -match '^\:(\d+)$') { $Matches[1] } else { "" }
if ([string]::IsNullOrWhiteSpace($httpPort)) {
  # best-effort extraction
  if ($httpBase -match ':(\d+)$') { $httpPort = $Matches[1] } else { $httpPort = "8080" }
}

Write-Host "projDir=$projDir"
Write-Host "ES=$ES_URL index=$ES_INDEX"
Write-Host "HTTP=$httpBase"
Write-Host ("MySQL={0}:{1} db={2} table={3} user={4}" -f $MYSQL_HOST, $MYSQL_PORT, $MYSQL_DB, $MYSQL_TABLE, $MYSQL_USER)

$cursorFullPath = Resolve-CursorPath -RelOrAbs $MYSQL_CURSOR_FILE -RootDir $projDir
Write-Host "MYSQL_CURSOR_FILE (resolved)=$cursorFullPath"

# Free HTTP port: previous `go run` may show as `go`, but built binaries may be `main`, `video-search-go`, etc.
# Only killing `go` misses those -> bind: Only one usage of each socket address...
if (-not $NoKillPort) {
  try {
    $pids = @{}
    Get-NetTCPConnection -LocalPort $httpPort -State Listen -ErrorAction SilentlyContinue | ForEach-Object {
      if ($_.OwningProcess -gt 0) { $pids[$_.OwningProcess] = $true }
    }
    foreach ($listenPid in $pids.Keys) {
      $p = Get-Process -Id $listenPid -ErrorAction SilentlyContinue
      if ($null -ne $p) {
        Write-Host ("Stopping listener on port {0}: PID={1} Name={2}" -f $httpPort, $listenPid, $p.ProcessName)
        Stop-Process -Id $listenPid -Force -ErrorAction SilentlyContinue | Out-Null
      }
    }
    Start-Sleep -Seconds 2
  } catch {
    # ignore
  }
} else {
  Write-Host "NoKillPort: not stopping processes; ensure port $httpPort is free."
}

# Delete cursor (optional but helps make the demo deterministic)
if (Test-Path $cursorFullPath) {
  Write-Host "Deleting cursor: $cursorFullPath"
  Remove-Item -Force $cursorFullPath
}

# Delete ES index
Write-Host "Deleting ES index (if exists): $ES_INDEX"
try {
  Invoke-RestMethod -Method Delete -Uri "$ES_URL/$ES_INDEX" -TimeoutSec 15 | Out-Null
} catch {
  # ignore 404
  try {
    if ($_.Exception.Response.StatusCode.value__ -ne 404) { throw }
  } catch {
    # if we can't read status code, rethrow
    throw
  }
}

# Start service with env vars
Write-Host "Starting service (go run .) ..."
$env:ES_URL = $ES_URL
$env:ES_INDEX = $ES_INDEX
$env:HTTP_ADDR = $HTTP_ADDR

$env:MYSQL_HOST = $MYSQL_HOST
$env:MYSQL_PORT = $MYSQL_PORT
$env:MYSQL_USER = $MYSQL_USER
$env:MYSQL_PASSWORD = $MYSQL_PASSWORD
$env:MYSQL_DB = $MYSQL_DB
$env:MYSQL_TABLE = $MYSQL_TABLE

$env:MYSQL_INIT_LIMIT = $MYSQL_INIT_LIMIT
$env:MYSQL_BATCH_SIZE = $MYSQL_BATCH_SIZE
$env:MYSQL_SYNC_INTERVAL_SEC = $MYSQL_SYNC_INTERVAL_SEC
$env:MYSQL_CURSOR_FILE = $cursorFullPath
$env:MYSQL_SEARCH_SYNC_MAX_WAIT_SEC = $MYSQL_SEARCH_SYNC_MAX_WAIT_SEC

$goProc = Start-Process -FilePath "go" -ArgumentList "run", "." -WorkingDirectory $projDir -PassThru -NoNewWindow

try {
  # Wait for /healthz
  Wait-Until -TimeoutSec $WaitSeconds -Label "/healthz ready" -ConditionScript {
    try {
      $hz = Try-InvokeRest -Method Get -Uri "$httpBase/healthz" -TimeoutSec 3
      return $hz.ok -eq $true
    } catch { return $false }
  }

  # Wait for MySQL initial sync to finish (metrics will be updated after noteMySQLSyncSuccess)
  Wait-Until -TimeoutSec $WaitSeconds -Label "mysql sync success total > 0" -ConditionScript {
    try {
      $metricsText = (Invoke-WebRequest -Method Get -Uri "$httpBase/metrics" -TimeoutSec 5 -UseBasicParsing).Content
      $v = Get-MetricValue -MetricName "video_search_mysql_sync_success_total" -MetricsText $metricsText
      return $v -gt 0
    } catch { return $false }
  }

  Write-Host "---- Sync Observations ----"
  if (Test-Path $cursorFullPath) {
    Write-Host "cursor=$cursorFullPath"
    Get-Content $cursorFullPath | Write-Host
  } else {
    Write-Host "cursor file not found: $cursorFullPath"
  }

  $esCount = (Try-InvokeRest -Method Get -Uri "$ES_URL/$ES_INDEX/_count" -TimeoutSec 10).count
  Write-Host "ES docs count: $esCount"

  # Basic search sanity check
  $kwEnc = [System.Uri]::EscapeDataString($TestKeyword)
  # Use -f so '&' is not parsed as call operator inside double-quoted strings
  $searchUrl = ('{0}/search?keyword={1}&page=1&page_size={2}' -f $httpBase, $kwEnc, $TestPageSize)
  $resp = Try-InvokeRest -Method Get -Uri $searchUrl -TimeoutSec 15
  Write-Host "search keyword=$TestKeyword total=$($resp.total) served_fallback=$($resp.served_fallback) cb_state=$($resp.cb_state)"
  if ($resp.results -ne $null -and $resp.results.Count -gt 0) {
    $ids = ($resp.results | Select-Object -First $TestPageSize | ForEach-Object { $_.id }) -join ","
    Write-Host "top ids: $ids"
  } else {
    Write-Host "top ids: (empty results)"
  }
}
finally {
  if (-not $KeepRunning -and $goProc -ne $null) {
    Write-Host "Stopping service PID=$($goProc.Id)"
    Stop-Process -Id $goProc.Id -Force | Out-Null
  }
}

Write-Host 'All done.'

